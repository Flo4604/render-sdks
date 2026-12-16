package render

import (
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// NameTag specifies a replacement name or an explicit removal for this render.
type NameTag struct {
	text *string
}

// SetNameTag replaces the inspected name for this render.
func SetNameTag(text string) *NameTag {
	return &NameTag{text: &text}
}

// ClearNameTag removes the inspected name for this render.
func ClearNameTag() *NameTag {
	return &NameTag{}
}

// MarshalJSON writes the replacement text or JSON null for removal.
func (tag NameTag) MarshalJSON() ([]byte, error) {
	return json.Marshal(tag.text)
}

func (tag NameTag) valid() bool {
	if tag.text == nil {
		return true
	}
	text := *tag.text
	if !utf8.ValidString(text) || utf8.RuneCountInString(text) > 20 {
		return false
	}
	if strings.ContainsAny(text, "\u2028\u2029") || strings.IndexFunc(text, unicode.IsControl) >= 0 {
		return false
	}
	return strings.IndexFunc(text, func(r rune) bool {
		return r != '\ufeff' && !unicode.IsSpace(r)
	}) >= 0
}
