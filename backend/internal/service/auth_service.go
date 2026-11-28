package service

import (
	"context"

	"connectrpc.com/connect"

	jirav1 "jira/backend/gen/jira/v1"
	"jira/backend/internal/auth"
)

type AuthService struct{ *Deps }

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
