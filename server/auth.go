package server

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Sandeshjadhav22/golaunch/seal"
	"github.com/Sandeshjadhav22/golaunch/store"
)

const (
	sessionCookie = "golaunch_session"
	stateCookie   = "golaunch_oauth_state"
	sessionLength = 30 * 24 * time.Hour
	// adminLogin is the user that GOLAUNCH_ADMIN_TOKEN logs in as.
	adminLogin = "admin"
)

type userKey struct{}

// authed only lets logged-in users through. It accepts the session cookie, a personal API token
// or the admin token (both as "Authorization: Bearer ...").
func (s *Server) authed(next func(http.ResponseWriter, *http.Request, *store.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, err := s.currentUser(r)
		if err != nil {
			httpError(w, http.StatusUnauthorized, "please log in")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)), u)
	}
}

func (s *Server) currentUser(r *http.Request) (*store.User, error) {
	if token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
		return s.userForToken(r.Context(), strings.TrimSpace(token))
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil, err
	}
	id, err := s.parseSession(c.Value)
	if err != nil {
		return nil, err
	}
	u, err := s.store.User(r.Context(), id)
	if err != nil {
		return nil, err
	}
	// Admin rights follow GOLAUNCH_ADMINS, so removing someone from it takes effect without a new login.
	if u.Login != adminLogin {
		if !s.cfg.mayLogIn(u.Login) {
			return nil, errors.New("user is no longer allowed")
		}
		u.Admin = s.cfg.isAdmin(u.Login)
	}
	return u, nil
}

func (s *Server) userForToken(ctx context.Context, token string) (*store.User, error) {
	if token == "" {
		return nil, errors.New("empty token")
	}
	if s.cfg.AdminToken != "" && subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.AdminToken)) == 1 {
		return s.store.UpsertUser(ctx, adminLogin, "Administrator", "", true, nil)
	}
	u, err := s.store.UserByToken(ctx, seal.HashToken(token))
	if err != nil {
		return nil, err
	}
	if u.Login != adminLogin {
		if !s.cfg.mayLogIn(u.Login) {
			return nil, errors.New("user is no longer allowed")
		}
		u.Admin = s.cfg.isAdmin(u.Login)
	}
	return u, nil
}

// Session cookie value: "<user id>.<expiry unix>.<signature>".
func (s *Server) newSession(userID int64) string {
	payload := fmt.Sprintf("%d.%d", userID, time.Now().Add(sessionLength).Unix())
	return payload + "." + s.box.Sign("session:"+payload)
}

func (s *Server) parseSession(v string) (int64, error) {
	i := strings.LastIndexByte(v, '.')
	if i < 0 {
		return 0, errors.New("bad session")
	}
	payload, sig := v[:i], v[i+1:]
	if !s.box.Verify("session:"+payload, sig) {
		return 0, errors.New("bad session signature")
	}
	idStr, expStr, ok := strings.Cut(payload, ".")
	if !ok {
		return 0, errors.New("bad session")
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return 0, errors.New("session expired")
	}
	return strconv.ParseInt(idStr, 10, 64)
}

func (s *Server) secureCookies() bool { return strings.HasPrefix(s.cfg.Host, "https://") }

func (s *Server) setSession(w http.ResponseWriter, userID int64) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: s.newSession(userID), Path: "/",
		MaxAge: int(sessionLength.Seconds()), HttpOnly: true, Secure: s.secureCookies(), SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.secureCookies(), SameSite: http.SameSiteLaxMode})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleTokenLogin lets someone log in to the web UI with the admin token or a personal API token.
func (s *Server) handleTokenLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token string `json:"token"`
	}
	if err := readJSON(r, &in); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	u, err := s.userForToken(r.Context(), strings.TrimSpace(in.Token))
	if err != nil {
		httpError(w, http.StatusUnauthorized, "that token is not valid")
		return
	}
	s.setSession(w, u.ID)
	writeJSON(w, http.StatusOK, u)
}

// ---------- GitHub OAuth ----------

func (s *Server) callbackURL() string { return s.cfg.Host + "/login/github/callback" }

func (s *Server) handleGitHubLogin(w http.ResponseWriter, r *http.Request) {
	if s.gh == nil {
		http.Error(w, "GitHub login is not configured on this server", http.StatusNotFound)
		return
	}
	state := seal.RandomToken(16)
	http.SetCookie(w, &http.Cookie{
		Name: stateCookie, Value: state, Path: "/login/github", MaxAge: 600,
		HttpOnly: true, Secure: s.secureCookies(), SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, s.gh.AuthorizeURL(s.callbackURL(), state), http.StatusFound)
}

func (s *Server) handleGitHubCallback(w http.ResponseWriter, r *http.Request) {
	if s.gh == nil {
		http.Error(w, "GitHub login is not configured on this server", http.StatusNotFound)
		return
	}
	fail := func(msg string) { http.Redirect(w, r, "/login?error="+urlQueryEscape(msg), http.StatusFound) }

	c, err := r.Cookie(stateCookie)
	if err != nil || c.Value == "" || subtle.ConstantTimeCompare([]byte(c.Value), []byte(r.URL.Query().Get("state"))) != 1 {
		fail("Login expired, please try again.")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: stateCookie, Value: "", Path: "/login/github", MaxAge: -1})
	if e := r.URL.Query().Get("error"); e != "" {
		fail("GitHub said: " + e)
		return
	}
	token, err := s.gh.Exchange(r.Context(), r.URL.Query().Get("code"), s.callbackURL())
	if err != nil {
		s.log.Warn("github login failed", "err", err)
		fail("GitHub login failed.")
		return
	}
	gu, err := s.gh.CurrentUser(r.Context(), token)
	if err != nil {
		s.log.Warn("github user lookup failed", "err", err)
		fail("Could not read your GitHub profile.")
		return
	}
	if !s.cfg.mayLogIn(gu.Login) {
		s.log.Warn("login refused", "login", gu.Login)
		fail(fmt.Sprintf("%s is not allowed to use this server. Ask an admin to add you to GOLAUNCH_ALLOWED_USERS.", gu.Login))
		return
	}
	sealed, err := s.box.Encrypt([]byte(token))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	name := gu.Name
	if name == "" {
		name = gu.Login
	}
	u, err := s.store.UpsertUser(r.Context(), gu.Login, name, gu.AvatarURL, s.cfg.isAdmin(gu.Login), sealed)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.log.Info("user logged in", "login", u.Login)
	s.setSession(w, u.ID)
	http.Redirect(w, r, "/", http.StatusFound)
}

// githubToken returns a user's decrypted GitHub token, or "" if they have none.
func (s *Server) githubToken(u *store.User) string {
	if u == nil || len(u.GitHubToken) == 0 {
		return ""
	}
	t, err := s.box.Decrypt(u.GitHubToken)
	if err != nil {
		s.log.Error("decrypt github token", "user", u.Login, "err", err)
		return ""
	}
	return string(t)
}

// repoToken is the GitHub token used for a repository's webhooks, statuses and clones: the token of
// whoever activated it.
func (s *Server) repoToken(ctx context.Context, repo *store.Repo) string {
	if repo.UserID == 0 {
		return ""
	}
	u, err := s.store.User(ctx, repo.UserID)
	if err != nil {
		return ""
	}
	return s.githubToken(u)
}

// canManage reports whether a user may change a repository's settings and secrets: server admins,
// whoever activated it, and anyone who is an admin of it on GitHub.
func (s *Server) canManage(ctx context.Context, u *store.User, repo *store.Repo) bool {
	if u.Admin || (repo.UserID != 0 && repo.UserID == u.ID) {
		return true
	}
	if s.gh == nil || repo.Forge != store.ForgeGitHub {
		return false
	}
	token := s.githubToken(u)
	if token == "" {
		return false
	}
	gr, err := s.gh.Repo(ctx, token, repo.FullName)
	return err == nil && gr.Admin
}

// runnerAuthed checks the runner secret and passes on the runner's name.
func (s *Server) runnerAuthed(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.RunnerSecret)) != 1 {
			httpError(w, http.StatusUnauthorized, "bad runner secret")
			return
		}
		name := strings.TrimSpace(r.Header.Get("X-Golaunch-Runner"))
		if name == "" || len(name) > 100 {
			httpError(w, http.StatusBadRequest, "X-Golaunch-Runner header with the runner's name is required")
			return
		}
		next(w, r, name)
	}
}
