package service

import (
	"connectrpc.com/connect"
	"context"
	"errors"
	"github.com/google/uuid"
	jirav1 "jira/backend/gen/jira/v1"
	"slices"
	"strings"
)

// keysetPage runs query (which must end in a WHERE clause on table alias a) newest first by
// (a.created_at, a.id), starting strictly before cursor (nil = from the newest), and returns up to size
// rows plus the token for the next, older page.
func keysetPage[T any](ctx context.Context, s querier, query, a, kind string, args []any, size int, cursor []string,
	scan func(scanner) (T, error), key func(T) (createdAt, id string)) ([]T, string, error) {
	if cursor != nil {
		query += ` AND (` + a + `.created_at < ? OR (` + a + `.created_at = ? AND ` + a + `.id < ?))`
		args = append(args, cursor[0], cursor[0], cursor[1])
	}
	query += ` ORDER BY ` + a + `.created_at DESC, ` + a + `.id DESC LIMIT ?`
	args = append(args, size+1) // one extra row tells whether an older page exists
	rows, err := s.Query(ctx, query, args...)
	if err != nil {
		return nil, "", errInternal(err)
	}
	defer rows.Close()
	var list []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, "", errInternal(err)
		}
		list = append(list, v)
	}
	if err := rows.Err(); err != nil {
		return nil, "", errInternal(err)
	}
	next := ""
	if len(list) > size {
		list = list[:size]
		at, id := key(list[size-1])
		next = encodeToken(kind, at, id)
	}
	return list, next, nil
}

// listComments returns up to size comments of an issue older than the cursor, oldest first, plus a token
// for the next older page.
func (s *IssueService) listComments(ctx context.Context, issueID string, size int, cursor []string) ([]*jirav1.Comment, string, error) {
	list, next, err := keysetPage(ctx, s.Store, `SELECT c.id, c.issue_id, c.author_id, u.name, u.avatar_url, c.body, c.created_at
		FROM comments c JOIN users u ON u.id = c.author_id WHERE c.issue_id = ?`, "c", "comments", []any{issueID}, size, cursor,
		func(r scanner) (*jirav1.Comment, error) {
			var c jirav1.Comment
			return &c, r.Scan(&c.Id, &c.IssueId, &c.AuthorId, &c.AuthorName, &c.AuthorAvatarUrl, &c.Body, &c.CreatedAt)
		},
		func(c *jirav1.Comment) (string, string) { return c.CreatedAt, c.Id })
	slices.Reverse(list) // fetched newest first, shown oldest first
	return list, next, err
}

// listHistory returns up to size history rows of an issue older than the cursor, newest first.
func (s *IssueService) listHistory(ctx context.Context, issueID string, size int, cursor []string) ([]*jirav1.IssueHistory, string, error) {
	return keysetPage(ctx, s.Store, `SELECT h.id, h.issue_id, COALESCE(h.actor_id, ''), COALESCE(u.name, ''), h.field, h.old_value, h.new_value, h.created_at
		FROM issue_history h LEFT JOIN users u ON u.id = h.actor_id WHERE h.issue_id = ?`, "h", "history", []any{issueID}, size, cursor,
		func(r scanner) (*jirav1.IssueHistory, error) {
			var h jirav1.IssueHistory
			return &h, r.Scan(&h.Id, &h.IssueId, &h.ActorId, &h.ActorName, &h.Field, &h.OldValue, &h.NewValue, &h.CreatedAt)
		},
		func(h *jirav1.IssueHistory) (string, string) { return h.CreatedAt, h.Id })
}

func (s *IssueService) ListComments(ctx context.Context, req *connect.Request[jirav1.ListCommentsRequest]) (*connect.Response[jirav1.ListCommentsResponse], error) {
	size, err := pageSize(req.Msg.PageSize, maxPageSize)
	if err != nil {
		return nil, err
	}
	cursor, err := decodeToken(req.Msg.PageToken, "comments", 2)
	if err != nil {
		return nil, err
	}
	if err := s.requireIssue(ctx, req.Msg.IssueId); err != nil {
		return nil, err
	}
	list, next, err := s.listComments(ctx, req.Msg.IssueId, size, cursor)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&jirav1.ListCommentsResponse{Comments: list, NextPageToken: next}), nil
}

func (s *IssueService) ListIssueHistory(ctx context.Context, req *connect.Request[jirav1.ListIssueHistoryRequest]) (*connect.Response[jirav1.ListIssueHistoryResponse], error) {
	size, err := pageSize(req.Msg.PageSize, maxPageSize)
	if err != nil {
		return nil, err
	}
	cursor, err := decodeToken(req.Msg.PageToken, "history", 2)
	if err != nil {
		return nil, err
	}
	if err := s.requireIssue(ctx, req.Msg.IssueId); err != nil {
		return nil, err
	}
	list, next, err := s.listHistory(ctx, req.Msg.IssueId, size, cursor)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&jirav1.ListIssueHistoryResponse{History: list, NextPageToken: next}), nil
}

// ---- Comments ---------------------------------------------------------------------

func (s *IssueService) AddComment(ctx context.Context, req *connect.Request[jirav1.AddCommentRequest]) (*connect.Response[jirav1.AddCommentResponse], error) {
	user, err := mustUser(ctx)
	if err != nil {
		return nil, err
	}
	body := strings.TrimSpace(req.Msg.Body)
	if body == "" {
		return nil, errInvalid("comment body is required")
	}
	if _, err := s.getIssue(ctx, req.Msg.IssueId); err != nil {
		return nil, err
	}
	c := &jirav1.Comment{Id: uuid.NewString(), IssueId: req.Msg.IssueId, AuthorId: user.Id, AuthorName: user.Name,
		AuthorAvatarUrl: user.AvatarUrl, Body: body, CreatedAt: historyNow()} // sub-second, so a page boundary never splits one second's comments arbitrarily
	if _, err := s.Store.Exec(ctx, `INSERT INTO comments (id, issue_id, author_id, body, created_at) VALUES (?, ?, ?, ?, ?)`,
		c.Id, c.IssueId, c.AuthorId, c.Body, c.CreatedAt); err != nil {
		return nil, errInternal(err)
	}
	s.SyncIssue(c.IssueId)
	return connect.NewResponse(&jirav1.AddCommentResponse{Comment: c}), nil
}

func (s *IssueService) DeleteComment(ctx context.Context, req *connect.Request[jirav1.DeleteCommentRequest]) (*connect.Response[jirav1.DeleteCommentResponse], error) {
	user, err := mustUser(ctx)
	if err != nil {
		return nil, err
	}
	var author, issueID string
	if err := s.Store.QueryRow(ctx, `SELECT author_id, issue_id FROM comments WHERE id = ?`, req.Msg.Id).Scan(&author, &issueID); err != nil {
		if isNoRows(err) {
			return nil, errNotFound("comment")
		}
		return nil, errInternal(err)
	}
	if author != user.Id {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("only the author can delete a comment"))
	}
	if _, err := s.Store.Exec(ctx, `DELETE FROM comments WHERE id = ?`, req.Msg.Id); err != nil {
		return nil, errInternal(err)
	}
	s.SyncIssue(issueID)
	return connect.NewResponse(&jirav1.DeleteCommentResponse{}), nil
}
