package graph

import (
	"context"
	"io"
	"mime"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
)

// OpenLink fetches the one file behind a link that anyone may open, as a browser would.
// Microsoft Graph always wants an account, so this uses SharePoint's own download
// address. That address is not in Microsoft's documentation, and a folder has none.
func (c *Client) OpenLink(ctx context.Context, link string) (body io.ReadCloser, name string, size int64, err error) {
	at, err := c.Link(link)
	if err != nil {
		return nil, "", 0, err
	}
	if strings.HasPrefix(at.Path, "/:f:/") {
		return nil, "", 0, ErrNeedsSignIn
	}
	q := at.Query()
	q.Set("download", "1")
	at.RawQuery = q.Encode()
	jar, err := cookiejar.New(nil) // the link hands out a cookie, kept for this one fetch
	if err != nil {
		return nil, "", 0, ErrBusy
	}
	visitor := *c
	visitor.HTTP = &http.Client{Transport: c.HTTP.Transport, Timeout: c.HTTP.Timeout, CheckRedirect: c.HTTP.CheckRedirect, Jar: jar}
	for next, hops := at, 0; hops < 6; hops++ {
		reply, err := visitor.get(ctx, "", next.String())
		if err != nil {
			return nil, "", 0, err
		}
		if reply.StatusCode >= 300 && reply.StatusCode < 400 {
			to, err := next.Parse(reply.Header.Get("Location"))
			_ = reply.Body.Close()
			// Sent on to a sign-in page, or anywhere else: not a link for anyone.
			if err != nil || to.Host != at.Host || to.Scheme != at.Scheme {
				return nil, "", 0, ErrNeedsSignIn
			}
			next = to
			continue
		}
		kind, _, _ := mime.ParseMediaType(reply.Header.Get("Content-Type"))
		_, disposition, _ := mime.ParseMediaType(reply.Header.Get("Content-Disposition"))
		if reply.StatusCode != http.StatusOK || kind == "text/html" || disposition["filename"] == "" {
			_ = reply.Body.Close()
			if refused(reply.StatusCode) == ErrBusy {
				return nil, "", 0, ErrBusy
			}
			return nil, "", 0, ErrNeedsSignIn
		}
		return reply.Body, disposition["filename"], reply.ContentLength, nil
	}
	return nil, "", 0, ErrNeedsSignIn
}

// Host is all that may be shown of a link that anyone may open: the rest of it is the key.
func Host(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return ""
	}
	return u.Host
}
