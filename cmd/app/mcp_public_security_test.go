package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"simpleAI/internal/mcppublic"
)

func TestPublicMCPRefreshReplayRevokesOnlyOneGrant(t *testing.T) {
	settings := fixtureSettings(t)
	p := launchPublicFixture(t, settings)
	e := p.start(t)
	id := e.register(t, "/register", chatGPTCallback)
	ownerCode := e.login(t, "/authorize", id, "owner", ownerPassword)
	owner := e.postForm(t, "/token", exchangeForm(id, ownerCode, pkceVerifier)).tokens(t)
	wifeCode := e.login(t, "/authorize", id, "wife", wifePassword)
	wife := e.postForm(t, "/token", exchangeForm(id, wifeCode, pkceVerifier)).tokens(t)
	rotated := e.postForm(t, "/token", refreshForm(id, owner.Refresh)).tokens(t)

	p.stop(t)
	e = launchPublicFixture(t, settings).start(t)
	e.mcp(t, http.MethodPost, "/mcp", listTools, rotated.Access).mcpResult(t, fixtureToolID)
	otherClient := e.register(t, "/register", chatGPTCallback)
	e.postForm(t, "/token", refreshForm(otherClient, owner.Refresh)).want(t, 400)
	e.mcp(t, http.MethodPost, "/mcp", listTools, rotated.Access).mcpResult(t, fixtureToolID)

	replay := e.postForm(t, "/token", refreshForm(id, owner.Refresh))
	replay.want(t, 400)
	var failure struct{ Error string }
	replay.decode(t, &failure)
	if failure.Error != "invalid_grant" {
		t.Fatalf("replay error = %q, want invalid_grant", failure.Error)
	}
	e.mcp(t, http.MethodPost, "/mcp", listTools, owner.Access).unauthorized(t, true)
	e.mcp(t, http.MethodPost, "/mcp", listTools, rotated.Access).unauthorized(t, true)
	e.postForm(t, "/token", refreshForm(id, rotated.Refresh)).want(t, 400)
	e.postForm(t, "/token", refreshForm(id, wife.Refresh)).tokens(t)
}

func TestPublicMCPGuessingSourceCannotLockAnotherOut(t *testing.T) {
	for key, value := range fixtureSettings(t) {
		t.Setenv(key, value)
	}
	cfg, err := mcppublic.ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	s, err := mcppublic.New(cfg, http.NotFoundHandler(), slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	registration := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/register", strings.NewReader(fmt.Sprintf(`{"redirect_uris":[%q]}`, chatGPTCallback)))
	r.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(registration, r)
	reply := wireReply{registration.Code, registration.Header(), registration.Body.Bytes()}
	reply.want(t, 201)
	var client struct {
		ID string `json:"client_id"`
	}
	reply.decode(t, &client)
	form := authorizeForm(client.ID, chatGPTCallback)
	form.Set("login", "wife")
	post := func(source, password string) wireReply {
		form.Set("password", password)
		r := httptest.NewRequest(http.MethodPost, "/authorize", strings.NewReader(form.Encode()))
		r.RemoteAddr = source
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return wireReply{w.Code, w.Header(), w.Body.Bytes()}
	}
	for i := 0; i < 5; i++ {
		post("192.0.2.1:40001", ownerPassword).want(t, 401)
	}
	post("192.0.2.2:40002", wifePassword).want(t, 303)
}

func TestPublicMCPTokensAreBoundToPublicURL(t *testing.T) {
	settings := fixtureSettings(t)
	p := launchPublicFixture(t, settings)
	e := p.start(t)
	id := e.register(t, "/register", chatGPTCallback)
	code := e.login(t, "/authorize", id, "owner", ownerPassword)
	pair := e.postForm(t, "/token", exchangeForm(id, code, pkceVerifier)).tokens(t)
	p.stop(t)

	settings["MCP_PUBLIC_URL"] = "https://changed.example.test"
	e = launchPublicFixture(t, settings).start(t)
	r := e.mcp(t, http.MethodPost, "/mcp", listTools, pair.Access)
	r.want(t, 401)
	if strings.Contains(string(r.body), fixtureToolID) || !strings.Contains(r.header.Get("WWW-Authenticate"), settings["MCP_PUBLIC_URL"]+"/.well-known/") {
		t.Fatal("changed public URL disclosed tools or advertised the wrong resource")
	}
	refresh := refreshForm(id, pair.Refresh)
	refresh.Del("resource")
	e.postForm(t, "/token", refresh).want(t, 400)
	refresh.Set("resource", settings["MCP_PUBLIC_URL"]+"/mcp")
	e.postForm(t, "/token", refresh).want(t, 400)
}
