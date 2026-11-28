package service

import (
	"encoding/base64"
	"strings"
)

// Page tokens are opaque to clients: base64url of NUL-separated fields, tagged by kind so a token from
// one list is rejected by another.
const (
	defaultPageSize = 50
	maxPageSize     = 200
	// maxIssuePageSize is higher because issue lists back whole screens.
	maxIssuePageSize = 500
)

func encodeToken(kind string, fields ...string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(kind + "\x00" + strings.Join(fields, "\x00")))
}

// decodeToken returns the n fields of a token of the given kind. An empty token yields nil, nil.
func decodeToken(tok, kind string, n int) ([]string, error) {
	if tok == "" {
		return nil, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil {
		return nil, errInvalid("invalid page_token")
	}
	parts := strings.Split(string(b), "\x00")
	if len(parts) != n+1 || parts[0] != kind {
		return nil, errInvalid("invalid page_token")
	}
	return parts[1:], nil
}

// pageSize applies the default (for 0) and the cap.
func pageSize(n int32, max int) (int, error) {
	switch {
	case n < 0:
		return 0, errInvalid("page_size must be >= 0")
	case n == 0:
		return defaultPageSize, nil
	case int(n) > max:
		return max, nil
	}
	return int(n), nil
}
