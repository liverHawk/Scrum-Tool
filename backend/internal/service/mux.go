package service

import (
	"net/http"

	"connectrpc.com/connect"

	"jira/backend/gen/jira/v1/jirav1connect"
	"jira/backend/internal/auth"
)

// NewMux mounts every ConnectRPC service behind the auth interceptor.
func NewMux(d *Deps) *http.ServeMux {
	opts := []connect.HandlerOption{
		connect.WithInterceptors(auth.NewInterceptor(d.Store, d.Allowed)),
		connect.WithReadMaxBytes(4 << 20),
	}
	mux := http.NewServeMux()
	mux.Handle(jirav1connect.NewAuthServiceHandler(&AuthService{d}, opts...))
	mux.Handle(jirav1connect.NewProjectServiceHandler(&ProjectService{d}, opts...))
	mux.Handle(jirav1connect.NewIssueServiceHandler(&IssueService{d}, opts...))
	mux.Handle(jirav1connect.NewSprintServiceHandler(&SprintService{d}, opts...))
	mux.Handle(jirav1connect.NewReportServiceHandler(&ReportService{d}, opts...))
	mux.Handle(jirav1connect.NewRetroServiceHandler(&RetroService{d}, opts...))
	mux.Handle(jirav1connect.NewAiServiceHandler(&AiService{d}, opts...))
	return mux
}
