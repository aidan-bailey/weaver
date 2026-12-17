package modelprovider

import "net/http"

// NoRedirectHTTPClient returns an HTTP client that never follows a redirect:
// it hands back the 3xx response itself. The client sends the API key in the
// X-Api-Key header, which Go does not strip on a redirect to another host (it
// strips only Authorization, Cookie and the like), so a provider URL, or a
// proxy in front of it, that redirects would carry the key to wherever it
// points. New uses it unless a caller passes its own client.
func NoRedirectHTTPClient() *http.Client {
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
