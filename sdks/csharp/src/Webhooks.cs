using System.Net;
using System.Net.Http.Headers;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using System.Text.RegularExpressions;

namespace FloatFrame.Render;

public sealed record Webhook(string Id, string Url, string State, int Revision, DateTimeOffset CreatedAt,
    DateTimeOffset UpdatedAt, DateTimeOffset? RetireAt, DateTimeOffset? LastSuccess, string? LastFailure, string? Secret)
{
    public override string ToString() => $"Webhook {Id} ({State}, revision {Revision})";
}

public sealed record WebhookUpdate(string? Url = null, string? Action = null);
public sealed record WebhookPage<T>(IReadOnlyList<T> Data, string? NextCursor);
public sealed record WebhookAttempt(DateTimeOffset At, int Attempt, int DurationMs, int? Status, string? Failure);
public sealed record WebhookDelivery(string Id, string EventId, string? Event, string State, int Attempts, string? Failure,
    DateTimeOffset? OccurredAt, DateTimeOffset CreatedAt, DateTimeOffset? NextRetry, string? RenderId,
    IReadOnlyList<WebhookAttempt>? History);
public sealed record WebhookInsights(DateTimeOffset Hour, int Events, int Delivered, int Failed, int Cancelled, int Pending,
    int Attempts, int Retries, double SuccessRate, double? OldestPendingSeconds, double? P50Ms, double? P95Ms);
public sealed record WebhookEventData(string? RenderId, string? Nonce);
public sealed record WebhookEvent(string Id, string Type, int Version, DateTimeOffset OccurredAt, WebhookEventData Data);

public sealed partial class RenderClient
{
    private sealed record HookMeta(string RequestId, string? NextCursor);
    private sealed record HookResponse<T>(T Data, HookMeta Meta);
    private sealed record Accepted(string Id);

    private static string ValidateHook(string id)
    {
        if (!Regex.IsMatch(id, @"\Awh_[a-f0-9]{32}\z"))
        {
            throw new ArgumentException("Invalid webhook ID", nameof(id));
        }

        return id;
    }

    private static string DeliveryPath(string id, string deliveryId)
    {
        if (!Guid.TryParseExact(deliveryId, "D", out var guid))
        {
            throw new ArgumentException("Invalid delivery ID", nameof(deliveryId));
        }

        return $"/{ValidateHook(id)}/deliveries/{guid:D}";
    }

    private static string Query(string? cursor = null, int? limit = null, string? renderId = null,
        string? state = null, DateTimeOffset? from = null, DateTimeOffset? to = null)
    {
        var values = new Dictionary<string, string?>
        {
            ["cursor"] = cursor, ["limit"] = limit?.ToString(System.Globalization.CultureInfo.InvariantCulture),
            ["renderId"] = renderId, ["state"] = state,
            ["from"] = from?.UtcDateTime.ToString("O"), ["to"] = to?.UtcDateTime.ToString("O"),
        };
        var parts = values.Where(p => p.Value is not null).Select(p => p.Key + "=" + Uri.EscapeDataString(p.Value!));
        var query = string.Join("&", parts);

        return query.Length == 0 ? "" : "?" + query;
    }

    // Do not replay a management mutation if its response is lost.
    private async Task<HookResponse<T>> HookRequest<T>(HttpMethod method, string path, CancellationToken token,
        object? body = null, int? revision = null)
    {
        using var deadline = CancellationTokenSource.CreateLinkedTokenSource(token);
        deadline.CancelAfter(timeout);
        using var request = new HttpRequestMessage(method, "v1/webhooks" + path);
        request.Headers.Authorization = new AuthenticationHeaderValue("Bearer", apiKey);
        request.Headers.Accept.Add(new("application/json"));
        if (body is not null)
        {
            request.Content = new StringContent(JsonSerializer.Serialize(body, Json), Encoding.UTF8, "application/json");
        }

        if (revision is not null)
        {
            request.Headers.IfMatch.Add(new EntityTagHeaderValue($"\"{revision}\""));
        }

        using var response = await http.SendAsync(request, HttpCompletionOption.ResponseHeadersRead, deadline.Token).ConfigureAwait(false);
        var payload = await ReadBody(response, deadline.Token).ConfigureAwait(false);
        if (!response.IsSuccessStatusCode)
        {
            Parse(response.StatusCode, payload);
        }

        if (method == HttpMethod.Delete && response.StatusCode == HttpStatusCode.NoContent)
        {
            return new(default!, new("", null));
        }

        try
        {
            var result = JsonSerializer.Deserialize<HookResponse<T>>(payload, Json);
            if (result is null || result.Data is null || string.IsNullOrEmpty(result.Meta?.RequestId))
            {
                throw InvalidResponse("Incomplete webhook response");
            }

            return result;
        }
        catch (JsonException)
        {
            throw InvalidResponse("Invalid webhook response");
        }
    }

    public async Task<Webhook> CreateWebhookAsync(string url, CancellationToken cancellationToken = default) =>
        (await HookRequest<Webhook>(HttpMethod.Post, "", cancellationToken, new { url }).ConfigureAwait(false)).Data;

    public async Task<Webhook> GetWebhookAsync(string id, CancellationToken cancellationToken = default) =>
        (await HookRequest<Webhook>(HttpMethod.Get, "/" + ValidateHook(id), cancellationToken).ConfigureAwait(false)).Data;

    public async Task<WebhookPage<Webhook>> ListWebhooksAsync(string? cursor = null, int? limit = null,
        CancellationToken cancellationToken = default)
    {
        var result = await HookRequest<Webhook[]>(HttpMethod.Get, Query(cursor, limit), cancellationToken).ConfigureAwait(false);
        return new(result.Data, result.Meta.NextCursor);
    }

    public async Task<Webhook> UpdateWebhookAsync(string id, int revision, WebhookUpdate update,
        CancellationToken cancellationToken = default)
    {
        if (revision < 1 || (update.Url is null) == (update.Action is null) || update.Action is not (null or "pause" or "resume"))
        {
            throw new ArgumentException("Supply a revision and either a URL or pause/resume action");
        }

        return (await HookRequest<Webhook>(HttpMethod.Patch, "/" + ValidateHook(id), cancellationToken, update, revision).ConfigureAwait(false)).Data;
    }

    public Task DeleteWebhookAsync(string id, CancellationToken cancellationToken = default) =>
        HookRequest<object>(HttpMethod.Delete, "/" + ValidateHook(id), cancellationToken);

    public async Task<Webhook> RotateWebhookAsync(string id, bool immediate = false, CancellationToken cancellationToken = default) =>
        (await HookRequest<Webhook>(HttpMethod.Post, $"/{ValidateHook(id)}/rotate", cancellationToken, new { immediate }).ConfigureAwait(false)).Data;

    public async Task<string> VerifyWebhookAsync(string id, CancellationToken cancellationToken = default) =>
        (await HookRequest<Accepted>(HttpMethod.Post, $"/{ValidateHook(id)}/verify", cancellationToken).ConfigureAwait(false)).Data.Id;

    public async Task<string> TestWebhookAsync(string id, CancellationToken cancellationToken = default) =>
        (await HookRequest<Accepted>(HttpMethod.Post, $"/{ValidateHook(id)}/test", cancellationToken).ConfigureAwait(false)).Data.Id;

    public async Task<WebhookPage<WebhookDelivery>> ListWebhookDeliveriesAsync(string id, string? cursor = null,
        int? limit = null, string? renderId = null, string? state = null, DateTimeOffset? from = null, DateTimeOffset? to = null,
        CancellationToken cancellationToken = default)
    {
        var path = $"/{ValidateHook(id)}/deliveries" + Query(cursor, limit, renderId, state, from, to);
        var result = await HookRequest<WebhookDelivery[]>(HttpMethod.Get, path, cancellationToken).ConfigureAwait(false);
        return new(result.Data, result.Meta.NextCursor);
    }

    public async Task<WebhookDelivery> GetWebhookDeliveryAsync(string id, string deliveryId, CancellationToken cancellationToken = default) =>
        (await HookRequest<WebhookDelivery>(HttpMethod.Get, DeliveryPath(id, deliveryId), cancellationToken).ConfigureAwait(false)).Data;

    public async Task<string> RetryWebhookDeliveryAsync(string id, string deliveryId, CancellationToken cancellationToken = default) =>
        (await HookRequest<Accepted>(HttpMethod.Post, DeliveryPath(id, deliveryId) + "/retry", cancellationToken).ConfigureAwait(false)).Data.Id;

    public async Task<IReadOnlyList<WebhookInsights>> GetWebhookInsightsAsync(string id,
        DateTimeOffset? from = null, DateTimeOffset? to = null, CancellationToken cancellationToken = default) =>
        (await HookRequest<WebhookInsights[]>(HttpMethod.Get, $"/{ValidateHook(id)}/insights" + Query(from: from, to: to), cancellationToken).ConfigureAwait(false)).Data;

    // Authenticate the exact bytes before parsing. Store event IDs to deduplicate retries.
    public static WebhookEvent VerifyWebhook(string secret, string id, string timestamp, string signature, byte[] rawBody)
    {
        var invalid = new CryptographicException("Invalid webhook signature, timestamp or event");
        if (!Regex.IsMatch(secret, @"\Awhsec_[A-Za-z0-9+/]{43}=\z") ||
            !Regex.IsMatch(id, @"\Aevt_[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}\z") ||
            !Regex.IsMatch(timestamp, @"\A[0-9]{1,12}\z") || !long.TryParse(timestamp, out var seconds) ||
            Math.Abs(DateTimeOffset.UtcNow.ToUnixTimeSeconds() - seconds) > 300 ||
            !Regex.IsMatch(signature, @"\Av1,[A-Za-z0-9+/]{43}=( v1,[A-Za-z0-9+/]{43}=)?\z"))
        {
            throw invalid;
        }

        using var mac = IncrementalHash.CreateHMAC(HashAlgorithmName.SHA256, Convert.FromBase64String(secret[6..]));
        mac.AppendData(Encoding.ASCII.GetBytes($"{id}.{timestamp}."));
        mac.AppendData(rawBody);
        var expected = mac.GetHashAndReset();
        if (!signature.Split(' ').Any(s => CryptographicOperations.FixedTimeEquals(expected, Convert.FromBase64String(s[3..]))))
        {
            throw invalid;
        }

        var message = JsonSerializer.Deserialize<WebhookEvent>(rawBody, Json);
        if (message?.Id != id || message.Version != 1 || message.OccurredAt == default || message.Data is null)
        {
            throw invalid;
        }

        return message.Type switch
        {
            "webhook.challenge" when !string.IsNullOrEmpty(message.Data.Nonce) => message,
            "webhook.test" => message,
            "render.completed" or "render.failed" when IdPattern.IsMatch(message.Data.RenderId ?? "") => message,
            _ => throw invalid,
        };
    }
}
