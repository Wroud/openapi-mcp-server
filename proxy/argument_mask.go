package proxy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const (
	maxLoggedMaskedBytes = 32 * 1024
	maxReadableNameBytes = 64
	readableObjectDepth  = 1
)

var (
	embeddedLink   = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^\s"'<>,\])]+`)
	schemelessLink = regexp.MustCompile(`(?i)^(?:[a-z0-9-]+\.)+[a-z]{2,}(?::\d+)?[/?#]\S*$`)
	readableName   = regexp.MustCompile("^[\\w!$()`.+,'\\-:?]+$")
	fileExtension  = regexp.MustCompile(`(?i)\.(?:jar|zip|mrpack|7z|rar|tar|gz|json|toml|html?|php)$`)
)

type argumentMasker struct {
	publicHosts []string
	budget      int
}

func maskedArguments(groups map[string]any, paths []string, publicHosts []string) map[string]string {
	masked := map[string]string{}
	masker := argumentMasker{publicHosts: publicHosts, budget: maxLoggedMaskedBytes}
	for _, path := range paths {
		value, ok := argumentAt(groups, path)
		if !ok {
			continue
		}
		var encoded bytes.Buffer
		encoder := json.NewEncoder(&encoded)
		encoder.SetEscapeHTML(false)
		if encoder.Encode(masker.value(value, 0)) == nil {
			masked[path] = strings.TrimSpace(encoded.String())
		}
	}
	return masked
}

func argumentAt(groups map[string]any, path string) (any, bool) {
	var value any = groups
	for _, field := range strings.Split(path, ".") {
		fields, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		if value, ok = fields[field]; !ok {
			return nil, false
		}
	}
	return value, true
}

func (m *argumentMasker) value(value any, depth int) any {
	m.budget--
	switch typed := value.(type) {
	case string:
		if depth > readableObjectDepth {
			return m.spend(maskShape(typed))
		}
		return m.spend(m.text(typed))
	case json.Number:
		return m.value(typed.String(), depth)
	case []any:
		items := make([]any, 0, len(typed))
		for i, item := range typed {
			if m.budget <= 0 {
				return append(items, fmt.Sprintf("+%d more", len(typed)-i))
			}
			items = append(items, m.value(item, depth))
		}
		return items
	case map[string]any:
		fields := make(map[string]any, len(typed))
		for _, name := range slices.Sorted(maps.Keys(typed)) {
			if m.budget <= 0 {
				fields["..."] = fmt.Sprintf("+%d more", len(typed)-len(fields))
				break
			}
			fields[m.spend(name)] = m.value(typed[name], depth+1)
		}
		return fields
	}
	return value
}

func (m *argumentMasker) spend(text string) string {
	text = truncateUTF8(text, maxLoggedValueBytes)
	m.budget -= len(text)
	return text
}

func (m *argumentMasker) text(text string) string {
	if schemelessLink.MatchString(text) {
		return strings.TrimPrefix(m.link("https://"+text), "https://")
	}
	if len(text) <= maxReadableNameBytes && readableName.MatchString(text) && !fileExtension.MatchString(text) {
		return text
	}
	var masked strings.Builder
	end := 0
	for _, span := range embeddedLink.FindAllStringIndex(text, -1) {
		masked.WriteString(maskShape(text[end:span[0]]))
		masked.WriteString(m.link(text[span[0]:span[1]]))
		end = span[1]
	}
	masked.WriteString(maskShape(text[end:]))
	return masked.String()
}

func (m *argumentMasker) link(text string) string {
	link, err := url.Parse(text)
	if err != nil || link.Hostname() == "" {
		return maskShape(text)
	}
	path := link.EscapedPath()
	if !m.public(link.Hostname()) {
		path = maskShape(path)
	}
	masked := link.Scheme + "://"
	if link.User != nil {
		masked += maskShape(link.User.String()) + "@"
	}
	masked += link.Host + path
	if link.RawQuery != "" {
		masked += "?" + maskShape(link.RawQuery)
	}
	if link.Fragment != "" {
		masked += "#" + maskShape(link.EscapedFragment())
	}
	return masked
}

func (m *argumentMasker) public(host string) bool {
	host = strings.ToLower(host)
	return slices.ContainsFunc(m.publicHosts, func(public string) bool {
		return host == public || strings.HasSuffix(host, "."+public)
	})
}

func maskShape(text string) string {
	extension := fileExtension.FindString(text)
	return strings.Map(func(char rune) rune {
		switch {
		case unicode.IsUpper(char):
			return 'X'
		case unicode.IsLetter(char), unicode.IsMark(char):
			return 'x'
		case unicode.IsNumber(char):
			return '0'
		}
		return char
	}, strings.TrimSuffix(text, extension)) + extension
}
