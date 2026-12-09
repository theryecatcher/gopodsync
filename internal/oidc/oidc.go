// Package oidc signs users in with an OpenID Connect provider, using the
// authorization code flow with PKCE.
package oidc

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Identity is what the provider says about a signed in user.
type Identity struct {
	Issuer   string
	Subject  string
	Username string
	Email    string
}

// Provider talks to one OpenID Connect provider. Discovery happens on first
// use, so the server starts while the provider is down.
type Provider struct {
	issuer, clientID, clientSecret string
	client                         *http.Client

	mu       sync.Mutex
	provider *gooidc.Provider
}

// New returns a provider for issuer. Identity providers usually run on the
// local network, so requests do not go through the feed fetcher's address checks.
func New(issuer, clientID, clientSecret string) *Provider {
	return &Provider{
		issuer: issuer, clientID: clientID, clientSecret: clientSecret,
		client: &http.Client{Timeout: 10 * time.Second},
	}
}

// NewVerifier returns a random PKCE code verifier.
func NewVerifier() string { return oauth2.GenerateVerifier() }

func (p *Provider) discover(ctx context.Context) (*gooidc.Provider, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.provider != nil {
		return p.provider, nil
	}
	op, err := gooidc.NewProvider(gooidc.ClientContext(ctx, p.client), p.issuer)
	if err != nil {
		return nil, fmt.Errorf("oidc discovery: %w", err)
	}
	p.provider = op
	return op, nil
}

func (p *Provider) oauth(op *gooidc.Provider, redirect string) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     p.clientID,
		ClientSecret: p.clientSecret,
		Endpoint:     op.Endpoint(),
		RedirectURL:  redirect,
		Scopes:       []string{gooidc.ScopeOpenID, "profile", "email"},
	}
}

// AuthURL returns where to send the browser to sign in.
func (p *Provider) AuthURL(ctx context.Context, redirect, state, nonce, verifier string) (string, error) {
	op, err := p.discover(ctx)
	if err != nil {
		return "", err
	}
	return p.oauth(op, redirect).AuthCodeURL(state, gooidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), nil
}

// Exchange redeems an authorization code and verifies the ID token it returns.
func (p *Provider) Exchange(ctx context.Context, redirect, code, nonce, verifier string) (*Identity, error) {
	op, err := p.discover(ctx)
	if err != nil {
		return nil, err
	}
	ctx = gooidc.ClientContext(ctx, p.client)
	tok, err := p.oauth(op, redirect).Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, fmt.Errorf("oidc token exchange: %w", err)
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok {
		return nil, errors.New("oidc: no id_token in token response")
	}
	idt, err := op.Verifier(&gooidc.Config{ClientID: p.clientID}).Verify(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("oidc: %w", err)
	}
	if idt.Nonce != nonce {
		return nil, errors.New("oidc: nonce mismatch")
	}
	if idt.Subject == "" {
		return nil, errors.New("oidc: empty subject")
	}
	var claims struct {
		PreferredUsername string `json:"preferred_username"`
		Email             string `json:"email"`
	}
	if err := idt.Claims(&claims); err != nil {
		return nil, fmt.Errorf("oidc claims: %w", err)
	}
	return &Identity{Issuer: idt.Issuer, Subject: idt.Subject, Username: claims.PreferredUsername, Email: claims.Email}, nil
}
