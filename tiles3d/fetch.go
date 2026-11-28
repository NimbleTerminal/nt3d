// Copyright (c) 2026 Neomantra Corp.

package nt3dtiles3d

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"
)

// Fetcher returns the bytes a URI names: a tileset, a subtree, or a tile's
// content. It is how everything outside the program is reached, so a cache,
// a test, or an archive is a Fetcher too. Fetch must be safe to call from
// several goroutines, and should give up when ctx is done.
//
// An error is shown to people: it should not say a URI's query or fragment,
// where keys travel (Redact takes them off). One that wraps fs.ErrNotExist,
// or a StatusError that says no, tells a caller that asking again is no use.
type Fetcher interface {
	Fetch(ctx context.Context, uri string) ([]byte, error)
}

// FetcherFunc is a function as a Fetcher.
type FetcherFunc func(ctx context.Context, uri string) ([]byte, error)

// Fetch calls f.
func (f FetcherFunc) Fetch(ctx context.Context, uri string) ([]byte, error) { return f(ctx, uri) }

// Resolve returns the URI that ref means inside the document at base: ref
// itself when it is absolute, and otherwise ref beside base, as a link is
// resolved on a web page. base and ref may be URLs or slash-separated paths.
// A data: URI, and a ref that climbs above a path base's root, are errors.
func Resolve(base, ref string) (string, error) {
	if len(ref) > maxURILength || len(base) > maxURILength {
		return "", fmt.Errorf("%w: uri of %d bytes", ErrTooLarge, max(len(ref), len(base)))
	}
	r, err := url.Parse(ref)
	if err != nil {
		return "", fmt.Errorf("nt3dtiles3d: uri: %w", withoutQuery(err))
	}
	if r.Scheme == "data" {
		return "", errors.New("nt3dtiles3d: data URIs are not supported")
	}
	b, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("nt3dtiles3d: base uri: %w", withoutQuery(err))
	}
	if r.IsAbs() || b.IsAbs() {
		return b.ResolveReference(r).String(), nil
	}
	// Two plain paths: join them, and keep the result under the root.
	p := r.Path
	if !strings.HasPrefix(p, "/") {
		p = path.Join(path.Dir(b.Path), p)
	}
	p = path.Clean(p)
	if p == ".." || strings.HasPrefix(p, "../") {
		return "", errors.New("nt3dtiles3d: uri climbs above its root")
	}
	return p, nil
}

// FS returns a Fetcher that reads slash-separated paths from fsys, such as
// os.DirFS of a directory holding a tileset, or an embedded one. A leading
// slash is dropped, and a query or fragment ignored.
func FS(fsys fs.FS) Fetcher {
	return FetcherFunc(func(ctx context.Context, uri string) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if i := strings.IndexAny(uri, "?#"); i >= 0 {
			uri = uri[:i]
		}
		if unescaped, err := url.PathUnescape(uri); err == nil {
			uri = unescaped
		}
		name := path.Clean(strings.TrimPrefix(uri, "/"))
		if !fs.ValidPath(name) {
			return nil, fmt.Errorf("nt3dtiles3d: %q is not a path in the file system", printable(uri, 128))
		}
		return fs.ReadFile(fsys, name)
	})
}

// HTTP is a Fetcher that asks a web server, natively and in a browser build
// alike. The zero value works.
type HTTP struct {
	// Client makes the requests; http.DefaultClient when nil.
	Client *http.Client
	// Prepare, when set, sees each request before it is sent, to add
	// headers, and sees it again for each redirect followed, after the
	// Authorization and Cookie headers of the request before have been
	// taken off: credentials go only where Prepare puts them. Bearer
	// returns one that adds a token.
	Prepare func(*http.Request)
	// MaxBytes is the most bytes one response may have: 256 MiB when zero.
	// A longer one is an error that wraps ErrTooLarge.
	MaxBytes int64
}

// Fetch gets uri, which must be an http or https URL.
func (h *HTTP) Fetch(ctx context.Context, uri string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
	if err != nil {
		return nil, fmt.Errorf("nt3dtiles3d: %w", withoutQuery(err))
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return nil, fmt.Errorf("nt3dtiles3d: cannot fetch a %q uri over HTTP", printable(req.URL.Scheme, 16))
	}
	if h != nil && h.Prepare != nil {
		h.Prepare(req)
	}
	client := http.DefaultClient
	if h != nil && h.Client != nil {
		client = h.Client
	}
	if h != nil && h.Prepare != nil {
		// A redirect is a new request to somewhere the server chose. The
		// standard client copies the first request's headers onto it, its
		// Authorization included when the host is the same or a subdomain,
		// even from https down to http. Prepare decides again for each
		// place a request is sent, starting without credentials.
		follow := *client
		check := client.CheckRedirect
		follow.CheckRedirect = func(next *http.Request, via []*http.Request) error {
			next.Header.Del("Authorization")
			next.Header.Del("Cookie")
			h.Prepare(next)
			if check != nil {
				return check(next, via)
			}
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			return nil
		}
		client = &follow
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("nt3dtiles3d: %w", withoutQuery(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &StatusError{Code: resp.StatusCode, Status: printable(resp.Status, 64), URI: printable(Redact(resp.Request.URL.String()), 256)}
	}
	limit := int64(256 << 20)
	if h != nil && h.MaxBytes > 0 {
		limit = h.MaxBytes
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("nt3dtiles3d: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: response over %d bytes", ErrTooLarge, limit)
	}
	return data, nil
}

// StatusError is a server's answer other than 200 OK. Code tells a failure
// worth asking again for, such as 429 or 503, from one that is not, such as
// 404.
type StatusError struct {
	Code   int
	Status string // The status line's text, printable.
	URI    string // Where was asked, without its query or fragment (Redact).
}

func (e *StatusError) Error() string { return "nt3dtiles3d: " + e.URI + ": " + e.Status }

// Redact returns uri as it is safe to show in an error or on screen: without
// its query and fragment, where keys and tokens travel, and with a password
// in it masked. A URI that cannot be read as one is cut at its first '?' or
// '#'.
func Redact(uri string) string {
	u, err := url.Parse(uri)
	if err != nil {
		if i := strings.IndexAny(uri, "?#"); i >= 0 {
			uri = uri[:i]
		}
		return uri
	}
	u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = "", false, "", ""
	return u.Redacted()
}

// withoutQuery returns err with the URL it quotes redacted: the standard
// library's URL errors carry the whole URL, query included. What failed is
// still what it unwraps to.
func withoutQuery(err error) error {
	var quoted *url.Error
	if !errors.As(err, &quoted) {
		return err
	}
	return fmt.Errorf("%s %s: %w", strings.ToLower(quoted.Op), printable(Redact(quoted.URL), 256), quoted.Err)
}

// Bearer returns a Prepare for HTTP that sends token as a bearer token, and
// only where it is safe to: to an https URL on the same host as origin, the
// tileset's own URL. A tile that links to another server, or to plain http,
// is fetched without it, and so is a redirect to either.
func Bearer(token, origin string) func(*http.Request) {
	home, err := url.Parse(origin)
	return func(req *http.Request) {
		if err != nil || token == "" || req.URL.Scheme != "https" || home.Scheme != "https" || !strings.EqualFold(req.URL.Host, home.Host) {
			return
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
}
