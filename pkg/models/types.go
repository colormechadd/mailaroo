package models

import (
	"encoding/json"
	"fmt"
	"strings"
)

// StringArray is a dialect-agnostic []string that scans both PostgreSQL text[]
// literals (e.g. `{a,b}`) and JSON arrays (e.g. `["a","b"]`, used by SQLite).
type StringArray []string

func (a *StringArray) Scan(src any) error {
	if src == nil {
		*a = StringArray{}
		return nil
	}

	var raw string
	switch v := src.(type) {
	case string:
		raw = v
	case []byte:
		raw = string(v)
	default:
		return fmt.Errorf("models.StringArray: unsupported scan type %T", src)
	}

	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" || trimmed == "[]" {
		*a = StringArray{}
		return nil
	}

	if strings.HasPrefix(trimmed, "[") {
		var out []string
		if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
			return fmt.Errorf("models.StringArray: invalid JSON array: %w", err)
		}
		*a = StringArray(out)
		return nil
	}

	if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
		out, err := parsePostgresTextArray(trimmed[1 : len(trimmed)-1])
		if err != nil {
			return fmt.Errorf("models.StringArray: invalid postgres array: %w", err)
		}
		*a = StringArray(out)
		return nil
	}

	return fmt.Errorf("models.StringArray: unrecognized array format %q", raw)
}

func parsePostgresTextArray(inner string) ([]string, error) {
	var result []string
	var cur strings.Builder
	inQuotes := false
	escaped := false

	for i := 0; i < len(inner); i++ {
		ch := inner[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if inQuotes {
			switch ch {
			case '\\':
				escaped = true
			case '"':
				inQuotes = false
			default:
				cur.WriteByte(ch)
			}
			continue
		}
		switch ch {
		case '"':
			inQuotes = true
		case ',':
			result = append(result, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(ch)
		}
	}
	if inQuotes || escaped {
		return nil, fmt.Errorf("unterminated quote or escape")
	}
	result = append(result, cur.String())
	return result, nil
}
