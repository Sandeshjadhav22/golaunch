package github

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

func TestVerifySignature(t *testing.T) {
	body := []byte(`{"a":1}`)
	if !VerifySignature("s3cret", body, sign("s3cret", body)) {
		t.Fatal("valid signature rejected")
	}
	if VerifySignature("s3cret", body, sign("other", body)) {
		t.Fatal("wrong secret accepted")
	}
	if VerifySignature("s3cret", []byte(`{"a":2}`), sign("s3cret", body)) {
		t.Fatal("changed body accepted")
	}
	if VerifySignature("", body, sign("", body)) {
		t.Fatal("empty secret must never verify")
	}
}

func TestParsePush(t *testing.T) {
	body := []byte(`{"ref":"refs/heads/main","after":"abc123","compare":"c",
	  "repository":{"full_name":"team/app"},
	  "head_commit":{"message":"fix bug","url":"https://github.com/team/app/commit/abc123"},
	  "sender":{"login":"sandesh","avatar_url":"a.png"}}`)
	ev, err := ParseHook("push", body)
	if err != nil || ev == nil {
		t.Fatalf("parse: %v %v", ev, err)
	}
	if ev.Event != "push" || ev.Branch != "main" || ev.Commit != "abc123" || ev.Message != "fix bug" || ev.Author != "sandesh" {
		t.Fatalf("push parsed wrong: %+v", ev)
	}

	tag, _ := ParseHook("push", []byte(`{"ref":"refs/tags/v1.0","after":"def","repository":{"full_name":"team/app"}}`))
	if tag == nil || tag.Event != "tag" || tag.Tag != "v1.0" {
		t.Fatalf("tag parsed wrong: %+v", tag)
	}
	deleted, _ := ParseHook("push", []byte(`{"ref":"refs/heads/x","after":"0000000000000000000000000000000000000000","deleted":true}`))
	if deleted != nil {
		t.Fatal("deleted branch should not start a build")
	}
	if ev, _ := ParseHook("ping", []byte(`{}`)); ev != nil {
		t.Fatal("ping should be ignored")
	}
}

func TestParsePullRequest(t *testing.T) {
	mk := func(action, headRepo string) []byte {
		return []byte(`{"action":"` + action + `","number":7,"repository":{"full_name":"team/app"},
		"pull_request":{"title":"Add thing","html_url":"u","user":{"login":"dev"},
		"head":{"ref":"feature","sha":"f00","repo":{"full_name":"` + headRepo + `"}},
		"base":{"ref":"main","repo":{"full_name":"team/app"}}}}`)
	}
	ev, err := ParseHook("pull_request", mk("opened", "team/app"))
	if err != nil || ev == nil {
		t.Fatalf("parse: %v %v", ev, err)
	}
	if ev.Ref != "refs/pull/7/head" || ev.Branch != "main" || ev.PRSourceBranch != "feature" || ev.Fork || ev.Commit != "f00" {
		t.Fatalf("pr parsed wrong: %+v", ev)
	}
	fork, _ := ParseHook("pull_request", mk("synchronize", "stranger/app"))
	if fork == nil || !fork.Fork {
		t.Fatal("fork PR not detected")
	}
	if closed, _ := ParseHook("pull_request", mk("closed", "team/app")); closed != nil {
		t.Fatal("closed PR should be ignored")
	}
}

func TestAPICalls(t *testing.T) {
	var gotStatus map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/repos/team/app/statuses/abc":
			_ = json.NewDecoder(r.Body).Decode(&gotStatus)
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodPost && r.URL.Path == "/repos/team/app/hooks":
			_, _ = w.Write([]byte(`{"id":42}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/repos/team/app/hooks/42":
			w.WriteHeader(http.StatusNotFound) // already gone
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Not Found"}`))
		}
	}))
	defer srv.Close()
	c := New("id", "secret")
	c.APIURL = srv.URL
	ctx := context.Background()

	if err := c.SetStatus(ctx, "tok", "team/app", "abc", StateSuccess, "http://ci/x", "Build passed", "ci"); err != nil {
		t.Fatal(err)
	}
	if gotStatus["state"] != "success" || gotStatus["context"] != "ci" {
		t.Fatalf("status body: %v", gotStatus)
	}
	id, err := c.CreateHook(ctx, "tok", "team/app", "http://ci/hook/github", "s")
	if err != nil || id != 42 {
		t.Fatalf("create hook: %d %v", id, err)
	}
	if err := c.DeleteHook(ctx, "tok", "team/app", 42); err != nil {
		t.Fatalf("deleting a missing hook should be fine: %v", err)
	}
	_, err = c.Repo(ctx, "tok", "team/missing")
	if e, ok := err.(*APIError); !ok || e.Status != 404 {
		t.Fatalf("want 404 APIError, got %v", err)
	}
}
