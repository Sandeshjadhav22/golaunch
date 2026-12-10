package github

import (
	"encoding/json"
	"fmt"
	"strings"
)

// HookEvent is a webhook turned into the fields a build needs. Event is one of the pipeline event
// names (push, pull_request, tag).
type HookEvent struct {
	Repo           string
	Event          string
	Ref            string // what to fetch: refs/heads/main, refs/tags/v1, refs/pull/7/head
	Branch         string // for pull requests, the branch the PR targets
	Tag            string
	Commit         string
	Message        string
	Author         string
	AuthorAvatar   string
	Link           string
	PRNumber       int
	PRSourceBranch string
	Fork           bool
}

// ParseHook reads a webhook. It returns (nil, nil) for events that should not start a build
// (pings, deleted branches, closed pull requests, ...).
func ParseHook(eventHeader string, body []byte) (*HookEvent, error) {
	switch eventHeader {
	case "push":
		return parsePush(body)
	case "pull_request":
		return parsePullRequest(body)
	default:
		return nil, nil
	}
}

type hookRepo struct {
	FullName string `json:"full_name"`
}

func parsePush(body []byte) (*HookEvent, error) {
	var p struct {
		Ref        string   `json:"ref"`
		After      string   `json:"after"`
		Deleted    bool     `json:"deleted"`
		Compare    string   `json:"compare"`
		Repository hookRepo `json:"repository"`
		HeadCommit *struct {
			Message string `json:"message"`
			URL     string `json:"url"`
		} `json:"head_commit"`
		Sender struct {
			Login     string `json:"login"`
			AvatarURL string `json:"avatar_url"`
		} `json:"sender"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, fmt.Errorf("bad push payload: %w", err)
	}
	if p.Deleted || p.After == "" || strings.Trim(p.After, "0") == "" {
		return nil, nil // branch or tag deleted
	}
	ev := &HookEvent{
		Repo: p.Repository.FullName, Ref: p.Ref, Commit: p.After,
		Author: p.Sender.Login, AuthorAvatar: p.Sender.AvatarURL, Link: p.Compare,
	}
	if p.HeadCommit != nil {
		ev.Message = p.HeadCommit.Message
		ev.Link = p.HeadCommit.URL
	}
	switch {
	case strings.HasPrefix(p.Ref, "refs/heads/"):
		ev.Event, ev.Branch = "push", strings.TrimPrefix(p.Ref, "refs/heads/")
	case strings.HasPrefix(p.Ref, "refs/tags/"):
		ev.Event, ev.Tag = "tag", strings.TrimPrefix(p.Ref, "refs/tags/")
	default:
		return nil, nil
	}
	return ev, nil
}

func parsePullRequest(body []byte) (*HookEvent, error) {
	var p struct {
		Action      string   `json:"action"`
		Number      int      `json:"number"`
		Repository  hookRepo `json:"repository"`
		PullRequest struct {
			Title   string `json:"title"`
			HTMLURL string `json:"html_url"`
			User    struct {
				Login     string `json:"login"`
				AvatarURL string `json:"avatar_url"`
			} `json:"user"`
			Head struct {
				Ref  string    `json:"ref"`
				SHA  string    `json:"sha"`
				Repo *hookRepo `json:"repo"`
			} `json:"head"`
			Base struct {
				Ref  string   `json:"ref"`
				Repo hookRepo `json:"repo"`
			} `json:"base"`
		} `json:"pull_request"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, fmt.Errorf("bad pull_request payload: %w", err)
	}
	switch p.Action {
	case "opened", "synchronize", "reopened":
	default:
		return nil, nil
	}
	pr := p.PullRequest
	// A deleted fork has no head repo; treat it as a fork so it never gets secrets.
	fork := pr.Head.Repo == nil || !strings.EqualFold(pr.Head.Repo.FullName, pr.Base.Repo.FullName)
	return &HookEvent{
		Repo:           p.Repository.FullName,
		Event:          "pull_request",
		Ref:            fmt.Sprintf("refs/pull/%d/head", p.Number),
		Branch:         pr.Base.Ref,
		Commit:         pr.Head.SHA,
		Message:        pr.Title,
		Author:         pr.User.Login,
		AuthorAvatar:   pr.User.AvatarURL,
		Link:           pr.HTMLURL,
		PRNumber:       p.Number,
		PRSourceBranch: pr.Head.Ref,
		Fork:           fork,
	}, nil
}
