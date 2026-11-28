package service

import (
	"connectrpc.com/connect"
	"context"
	"errors"
	"github.com/google/uuid"
	jirav1 "jira/backend/gen/jira/v1"
)

// ---- Links ------------------------------------------------------------------------
// The DB stores BLOCKS / RELATES_TO / DUPLICATES from source to target. BLOCKED_BY is a
// view of a BLOCKS row seen from the target, and is stored by swapping the endpoints.

func (s *IssueService) listLinks(ctx context.Context, issueID string) ([]*jirav1.IssueLink, error) {
	rows, err := s.Store.Query(ctx, `
		SELECT l.id, l.source_issue_id, l.target_issue_id, l.link_type,
		       o.id, o.key, o.title, o.type, o.status_id
		FROM issue_links l
		JOIN issues o ON o.id = CASE WHEN l.source_issue_id = ? THEN l.target_issue_id ELSE l.source_issue_id END
		WHERE l.source_issue_id = ? OR l.target_issue_id = ?
		ORDER BY o.key`, issueID, issueID, issueID)
	if err != nil {
		return nil, errInternal(err)
	}
	defer rows.Close()
	var out []*jirav1.IssueLink
	for rows.Next() {
		var l jirav1.IssueLink
		var lt, ot string
		if err := rows.Scan(&l.Id, &l.SourceIssueId, &l.TargetIssueId, &lt,
			&l.LinkedIssueId, &l.LinkedIssueKey, &l.LinkedIssueTitle, &ot, &l.LinkedIssueStatusId); err != nil {
			return nil, errInternal(err)
		}
		l.LinkedIssueType = issueTypeFromDB(ot)
		incoming := l.TargetIssueId == issueID
		switch lt {
		case "BLOCKS":
			l.LinkType = jirav1.LinkType_LINK_TYPE_BLOCKS
			if incoming {
				l.LinkType = jirav1.LinkType_LINK_TYPE_BLOCKED_BY
			}
		case "DUPLICATES":
			l.LinkType = jirav1.LinkType_LINK_TYPE_DUPLICATES
		default:
			l.LinkType = jirav1.LinkType_LINK_TYPE_RELATES_TO
		}
		out = append(out, &l)
	}
	return out, rows.Err()
}

func (s *IssueService) CreateIssueLink(ctx context.Context, req *connect.Request[jirav1.CreateIssueLinkRequest]) (*connect.Response[jirav1.CreateIssueLinkResponse], error) {
	m := req.Msg
	if m.SourceIssueId == m.TargetIssueId {
		return nil, errInvalid("cannot link an issue to itself")
	}
	src, err := s.getIssue(ctx, m.SourceIssueId)
	if err != nil {
		return nil, err
	}
	dst, err := s.getIssue(ctx, m.TargetIssueId)
	if err != nil {
		return nil, err
	}
	if src.ProjectId != dst.ProjectId {
		return nil, errInvalid("linked issues must belong to the same project")
	}
	from, to := m.SourceIssueId, m.TargetIssueId
	var dbType string
	switch m.LinkType {
	case jirav1.LinkType_LINK_TYPE_BLOCKS:
		dbType = "BLOCKS"
	case jirav1.LinkType_LINK_TYPE_BLOCKED_BY:
		dbType, from, to = "BLOCKS", to, from
	case jirav1.LinkType_LINK_TYPE_DUPLICATES:
		dbType = "DUPLICATES"
	case jirav1.LinkType_LINK_TYPE_RELATES_TO:
		dbType = "RELATES_TO"
	default:
		return nil, errInvalid("link_type is required")
	}
	var dup int
	if err := s.Store.QueryRow(ctx, `SELECT COUNT(*) FROM issue_links WHERE link_type = ? AND
		((source_issue_id = ? AND target_issue_id = ?) OR (source_issue_id = ? AND target_issue_id = ?))`,
		dbType, from, to, to, from).Scan(&dup); err != nil {
		return nil, errInternal(err)
	}
	if dup > 0 {
		return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("link already exists"))
	}
	id := uuid.NewString()
	if _, err := s.Store.Exec(ctx, `INSERT INTO issue_links (id, source_issue_id, target_issue_id, link_type) VALUES (?, ?, ?, ?)`,
		id, from, to, dbType); err != nil {
		return nil, errInternal(err)
	}
	links, err := s.listLinks(ctx, m.SourceIssueId)
	if err != nil {
		return nil, err
	}
	for _, l := range links {
		if l.Id == id {
			return connect.NewResponse(&jirav1.CreateIssueLinkResponse{Link: l}), nil
		}
	}
	return nil, errInternal(errors.New("created link not found"))
}

func (s *IssueService) DeleteIssueLink(ctx context.Context, req *connect.Request[jirav1.DeleteIssueLinkRequest]) (*connect.Response[jirav1.DeleteIssueLinkResponse], error) {
	res, err := s.Store.Exec(ctx, `DELETE FROM issue_links WHERE id = ?`, req.Msg.Id)
	if err != nil {
		return nil, errInternal(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errNotFound("link")
	}
	return connect.NewResponse(&jirav1.DeleteIssueLinkResponse{}), nil
}
