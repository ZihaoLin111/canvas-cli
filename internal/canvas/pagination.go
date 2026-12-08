package canvas

import (
	"context"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// listPages gets a built-in collection. Only the first request uses our query.
func listPages[T any](ctx context.Context, c *Client, endpoint string, query url.Values) ([]T, error) {
	query = maps.Clone(query)
	if query == nil {
		query = make(url.Values)
	}
	query.Set("per_page", "100")
	return collectPages(ctx, c, c.apiURL(endpoint, query), nil, decodeArrayPage[T])
}

func collectPages[T any](ctx context.Context, c *Client, target *url.URL, confirm ConfirmAPI, decode func(context.Context, io.Reader) ([]T, error)) ([]T, error) {
	results := make([]T, 0)
	seen := make(map[string]bool)

	for {
		requested := pageKey(target)
		if seen[requested] {
			return nil, paginationCycle()
		}
		seen[requested] = true
		res, err := c.getWithConfirmation(ctx, target, confirm)
		if err != nil {
			return nil, err
		}

		finalURL := target
		if res.Request != nil && res.Request.URL != nil {
			finalURL = res.Request.URL
		}
		if actual := pageKey(finalURL); actual != requested && seen[actual] {
			res.Body.Close()
			return nil, paginationCycle()
		} else {
			seen[actual] = true
		}
		page, err := decode(ctx, res.Body)
		res.Body.Close()
		if err != nil {
			return nil, err
		}
		results = append(results, page...)

		next, err := nextLink(res.Header)
		if err != nil {
			return nil, err
		}
		if next == "" {
			return results, nil
		}
		target, err = finalURL.Parse(next)
		if err != nil {
			return nil, &Error{Kind: ResponseError, message: "Canvas returned an invalid next-page link"}
		}
		if _, err := url.QueryUnescape(target.RawQuery); err != nil {
			return nil, &Error{Kind: ResponseError, message: "Canvas returned an invalid next-page link"}
		}
	}
}

func decodeArrayPage[T any](ctx context.Context, body io.Reader) ([]T, error) {
	var page []T
	if err := decodeJSON(ctx, body, &page); err != nil {
		return nil, err
	}
	if page == nil {
		return nil, expectedArray()
	}
	return page, nil
}

func expectedArray() error {
	return &Error{Kind: ResponseError, message: "Canvas pagination expected a JSON array"}
}

func pageKey(u *url.URL) string {
	port := strconv.FormatUint(httpsPort(u), 10)
	return u.Scheme + "://" + net.JoinHostPort(apiHostname(u), port) + u.RequestURI()
}

func paginationCycle() error {
	return &Error{Kind: ResponseError, message: "Canvas returned a pagination cycle"}
}

func nextLink(headers http.Header) (string, error) {
	var next string
	for _, header := range headers.Values("Link") {
		for _, link := range splitLinkHeader(header, ',') {
			link = strings.TrimSpace(link)
			if !strings.HasPrefix(link, "<") {
				continue
			}
			ref, attributes, found := strings.Cut(link[1:], ">")
			if !found || !nextRelation(attributes) {
				continue
			}
			if ref == "" || (next != "" && next != ref) {
				return "", &Error{Kind: ResponseError, message: "Canvas returned an invalid or ambiguous next-page link"}
			}
			next = ref
		}
	}
	return next, nil
}

func nextRelation(attributes string) bool {
	for _, param := range splitLinkHeader(attributes, ';') {
		key, value, ok := strings.Cut(strings.TrimSpace(param), "=")
		if ok && strings.EqualFold(strings.TrimSpace(key), "rel") {
			for _, relation := range strings.Fields(strings.Trim(strings.TrimSpace(value), "\"")) {
				if strings.EqualFold(relation, "next") {
					return true
				}
			}
		}
	}
	return false
}

// Link headers allow delimiters inside URI references and quoted parameters.
func splitLinkHeader(value string, delimiter byte) []string {
	var parts []string
	start := 0
	inURI, quoted, escaped := false, false, false
	for i := 0; i < len(value); i++ {
		ch := value[i]
		switch {
		case inURI:
			inURI = ch != '>'
		case escaped:
			escaped = false
		case quoted:
			switch ch {
			case '\\':
				escaped = true
			case '"':
				quoted = false
			}
		case ch == '<':
			inURI = true
		case ch == '"':
			quoted = true
		case ch == delimiter:
			parts = append(parts, value[start:i])
			start = i + 1
		}
	}
	return append(parts, value[start:])
}
