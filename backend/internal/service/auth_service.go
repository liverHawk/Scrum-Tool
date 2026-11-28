package service

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"sync"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	jirav1 "jira/backend/gen/jira/v1"
	"jira/backend/internal/auth"
)

type AuthService struct{ *Deps }

var dummyHash = sync.OnceValue(func() string {
	h, _ := auth.HashPassword("not-a-real-password")
	return h
})

func (s *AuthService) userResponse(ctx context.Context, u *jirav1.User) (*connect.Response[jirav1.AuthResponse], error) {
	token, expires, err := auth.CreateSession(ctx, s.Store, u.Id)
	if err != nil {
		return nil, errInternal(err)
	}
	resp := connect.NewResponse(&jirav1.AuthResponse{User: u, Token: token})
	resp.Header().Add("Set-Cookie", auth.CookieHeader(token, expires, s.SecureCookie))
	return resp, nil
}

func (s *AuthService) Register(ctx context.Context, req *connect.Request[jirav1.RegisterRequest]) (*connect.Response[jirav1.AuthResponse], error) {
	email := strings.ToLower(strings.TrimSpace(req.Msg.Email))
	name := strings.TrimSpace(req.Msg.Name)
	addr, err := mail.ParseAddress(email)
	if err != nil {
		return nil, errInvalid("invalid email address")
	}
	email = strings.ToLower(addr.Address) // "Bob <bob@x.com>" is stored as bob@x.com
	if len(req.Msg.Password) < 8 {
		return nil, errInvalid("password must be at least 8 characters")
	}
	if len(req.Msg.Password) > 72 { // bcrypt's hard limit; anything longer would fail as an opaque Internal error
		return nil, errInvalid("password must be at most 72 bytes")
	}
	if name == "" {
		name = strings.SplitN(email, "@", 2)[0]
	}
	var n int
	if err := s.Store.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE email = ?`, email).Scan(&n); err != nil {
		return nil, errInternal(err)
	}
	if n > 0 {
		return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("email already registered"))
	}
	hash, err := auth.HashPassword(req.Msg.Password)
	if err != nil {
		return nil, errInternal(err)
	}
	u := &jirav1.User{Id: uuid.NewString(), Email: email, Name: name, CreatedAt: now()}
	if _, err := s.Store.Exec(ctx,
		`INSERT INTO users (id, email, password_hash, name, avatar_url, created_at) VALUES (?, ?, ?, ?, '', ?)`,
		u.Id, u.Email, hash, u.Name, u.CreatedAt); err != nil {
		return nil, errInternal(err)
	}
	return s.userResponse(ctx, u)
}

func (s *AuthService) Login(ctx context.Context, req *connect.Request[jirav1.LoginRequest]) (*connect.Response[jirav1.AuthResponse], error) {
	email := strings.ToLower(strings.TrimSpace(req.Msg.Email))
	var u jirav1.User
	var hash string
	err := s.Store.QueryRow(ctx,
		`SELECT id, email, name, avatar_url, created_at, password_hash FROM users WHERE email = ?`, email).
		Scan(&u.Id, &u.Email, &u.Name, &u.AvatarUrl, &u.CreatedAt, &hash)
	// Same error for unknown user and wrong password to avoid account enumeration.
	bad := connect.NewError(connect.CodeUnauthenticated, errors.New("invalid email or password"))
	if err != nil {
		if isNoRows(err) {
			auth.CheckPassword(dummyHash(), req.Msg.Password) // keep timing close to the wrong-password path
			return nil, bad
		}
		return nil, errInternal(err)
	}
	if !auth.CheckPassword(hash, req.Msg.Password) {
		return nil, bad
	}
	return s.userResponse(ctx, &u)
}

func (s *AuthService) Logout(ctx context.Context, req *connect.Request[jirav1.LogoutRequest]) (*connect.Response[jirav1.LogoutResponse], error) {
	if token := auth.TokenFromContext(ctx); token != "" {
		if err := auth.DeleteSession(ctx, s.Store, token); err != nil {
			return nil, errInternal(err)
		}
	}
	resp := connect.NewResponse(&jirav1.LogoutResponse{})
	resp.Header().Add("Set-Cookie", auth.CookieHeader("", zeroTime, s.SecureCookie))
	return resp, nil
}

func (s *AuthService) GetMe(ctx context.Context, _ *connect.Request[jirav1.GetMeRequest]) (*connect.Response[jirav1.GetMeResponse], error) {
	u, err := auth.MustUser(ctx)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&jirav1.GetMeResponse{User: u}), nil
}

func (s *AuthService) GetAuthConfig(context.Context, *connect.Request[jirav1.GetAuthConfigRequest]) (*connect.Response[jirav1.GetAuthConfigResponse], error) {
	return connect.NewResponse(&jirav1.GetAuthConfigResponse{GoogleOauthEnabled: s.GoogleOAuth}), nil
}

func (s *AuthService) ListUsers(ctx context.Context, _ *connect.Request[jirav1.ListUsersRequest]) (*connect.Response[jirav1.ListUsersResponse], error) {
	rows, err := s.Store.Query(ctx, `SELECT id, email, name, avatar_url, created_at FROM users ORDER BY name`)
	if err != nil {
		return nil, errInternal(err)
	}
	defer rows.Close()
	out := &jirav1.ListUsersResponse{}
	for rows.Next() {
		var u jirav1.User
		if err := rows.Scan(&u.Id, &u.Email, &u.Name, &u.AvatarUrl, &u.CreatedAt); err != nil {
			return nil, errInternal(err)
		}
		out.Users = append(out.Users, &u)
	}
	return connect.NewResponse(out), rows.Err()
}
