package routes

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func cliSignIn(t *testing.T, server *httptest.Server, browser *http.Client) string {
	t.Helper()
	var login struct{ Secret, Code, URL string }
	postJSON(t, http.DefaultClient, server.URL+"/api/cli/login", "", nil, http.StatusOK, &login)
	if response, _ := browser.PostForm(server.URL+"/cli", url.Values{"code": {login.Code}}); response.StatusCode != http.StatusOK {
		t.Fatalf("allow: %s", response.Status)
	}
	var session struct{ Token string }
	postJSON(t, http.DefaultClient, server.URL+"/api/cli/login/finish", "", map[string]string{"secret": login.Secret}, http.StatusOK, &session)
	return session.Token
}

func TestSessions(t *testing.T) {
	server, browser, mails := testSite(t)
	signIn(t, server, browser, mails, "ada@example.com")
	token := cliSignIn(t, server, browser)
	getStatus(t, server.URL+"/api/cloud", token, http.StatusOK)

	postJSON(t, http.DefaultClient, server.URL+"/api/cli/logout", token, nil, http.StatusNoContent, nil)
	getStatus(t, server.URL+"/api/cloud", token, http.StatusUnauthorized)
	postJSON(t, http.DefaultClient, server.URL+"/api/cli/logout", token, nil, http.StatusUnauthorized, nil)
}

func getStatus(t *testing.T, address, token string, status int) {
	t.Helper()
	request, _ := http.NewRequest(http.MethodGet, address, nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != status {
		t.Errorf("GET %s: %s, want %d", address, response.Status, status)
	}
}
