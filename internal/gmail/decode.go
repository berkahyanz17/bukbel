package gmail

import (
	"encoding/base64"
	"html"
	"mime"
	"regexp"
	"strings"
	"unicode/utf8"
)

const maxText = 200 << 10 // cap extracted text at 200 KiB

// decodeData decodes Gmail's base64url body data (padding is optional).
func decodeData(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

// bodyText returns the readable text of a message payload. It prefers
// text/plain parts; if there are none it converts text/html. Attachments
// are ignored.
func bodyText(p *payload) string {
	var plain, htmlParts []string
	walk(p, &plain, &htmlParts)
	var out string
	switch {
	case len(plain) > 0:
		out = strings.Join(plain, "\n")
	case len(htmlParts) > 0:
		out = htmlToText(strings.Join(htmlParts, "\n"))
	}
	if len(out) > maxText {
		out = strings.ToValidUTF8(out[:maxText], "")
	}
	return out
}

func walk(p *payload, plain, htmlParts *[]string) {
	if p.Filename != "" { // attachment
		return
	}
	mt, params := parseType(p.header("Content-Type"), p.MimeType)
	if len(p.Parts) > 0 {
		for i := range p.Parts {
			walk(&p.Parts[i], plain, htmlParts)
		}
		return
	}
	if p.Body.Data == "" {
		return
	}
	raw, err := decodeData(p.Body.Data)
	if err != nil {
		return
	}
	text := decodeCharset(raw, params["charset"])
	switch mt {
	case "text/plain":
		*plain = append(*plain, text)
	case "text/html":
		*htmlParts = append(*htmlParts, text)
	}
}

func parseType(header, fallback string) (string, map[string]string) {
	if header != "" {
		if mt, params, err := mime.ParseMediaType(header); err == nil {
			return mt, params
		}
	}
	return strings.ToLower(fallback), nil
}

// decodeCharset handles UTF-8, ASCII and the Latin-1 family, which covers
// nearly all bank mail. Anything else is treated as UTF-8 with invalid
// bytes dropped.
func decodeCharset(b []byte, charset string) string {
	switch strings.ToLower(charset) {
	case "iso-8859-1", "latin1", "windows-1252", "cp1252":
		r := make([]rune, len(b))
		for i, c := range b {
			r[i] = rune(c)
		}
		return string(r)
	}
	if utf8.Valid(b) {
		return string(b)
	}
	return strings.ToValidUTF8(string(b), "\uFFFD")
}

var (
	reScript = regexp.MustCompile(`(?is)<(script|style|head)\b.*?</(script|style|head)>`)
	reComm   = regexp.MustCompile(`(?s)<!--.*?-->`)
	reBreak  = regexp.MustCompile(`(?i)<br\s*/?>|</(p|div|tr|li|h[1-6]|table|ul|ol)>`)
	reCell   = regexp.MustCompile(`(?i)</t[dh]>`)
	reTag    = regexp.MustCompile(`(?s)<[^>]*>`)
	reSpace  = regexp.MustCompile(`[ \t\r\f\v\x{00a0}]+`)
)

// htmlToText is a deliberately small HTML-to-text converter (the stdlib
// has no HTML parser). Block ends become newlines, table cells become
// spaces, tags are dropped and entities are decoded. Parsers should use
// loose regexes over the result rather than rely on exact spacing.
func htmlToText(s string) string {
	s = reScript.ReplaceAllString(s, " ")
	s = reComm.ReplaceAllString(s, " ")
	s = reBreak.ReplaceAllString(s, "\n")
	s = reCell.ReplaceAllString(s, " ")
	s = reTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	lines := strings.Split(s, "\n")
	out := lines[:0]
	for _, l := range lines {
		l = strings.TrimSpace(reSpace.ReplaceAllString(l, " "))
		if l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// decoder and decodeHeader handle RFC 2047 encoded words in headers.
func decoder() *mime.WordDecoder { return &mime.WordDecoder{} }

func decodeHeader(s string) string {
	if out, err := dec.DecodeHeader(s); err == nil {
		return out
	}
	return s
}
