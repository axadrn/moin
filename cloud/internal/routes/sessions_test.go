package routes

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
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

	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	var browserToken string
	for _, cookie := range browser.Jar.Cookies(parsed) {
		if cookie.Name == "session" {
			browserToken = cookie.Value
		}
	}
	if browserToken == "" {
		t.Fatal("missing browser session cookie")
	}
	getStatus(t, server.URL+"/api/cloud", browserToken, http.StatusUnauthorized)

	cliCookieClient := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	cliReq, _ := http.NewRequest(http.MethodGet, server.URL+"/cli?code=ABCD-EFGH", nil)
	cliReq.AddCookie(&http.Cookie{Name: "session", Value: token})
	cliResp, err := cliCookieClient.Do(cliReq)
	if err != nil {
		t.Fatal(err)
	}
	cliResp.Body.Close()
	if cliResp.StatusCode != http.StatusSeeOther || cliResp.Header.Get("Location") == "" {
		t.Errorf("GET /cli with cli token cookie = %s (%q), want 303 to /login", cliResp.Status, cliResp.Header.Get("Location"))
	}

	postReq, _ := http.NewRequest(http.MethodPost, server.URL+"/cli", strings.NewReader(url.Values{"code": {"ABCD-EFGH"}}.Encode()))
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postReq.AddCookie(&http.Cookie{Name: "session", Value: token})
	postResp, err := cliCookieClient.Do(postReq)
	if err != nil {
		t.Fatal(err)
	}
	postResp.Body.Close()
	if postResp.StatusCode != http.StatusForbidden {
		t.Errorf("POST /cli with cli token cookie = %s, want 403", postResp.Status)
	}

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
