package auth

import "net/http"

func LocalReportForTest(destination string) string { return localReport(destination) }

func (a *Auth) SetTransportForTest(transport http.RoundTripper) {
	a.nav.client.Transport = transport
}

func (a *Auth) SessionCountForTest() int {
	a.sessions.mu.Lock()
	defer a.sessions.mu.Unlock()
	return len(a.sessions.entries)
}
