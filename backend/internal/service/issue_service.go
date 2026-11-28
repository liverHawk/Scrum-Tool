package service

import (
	"connectrpc.com/connect"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"google.golang.org/protobuf/proto"
	jirav1 "jira/backend/gen/jira/v1"
	"log"
	"strconv"
	"strings"
	"unicode/utf8"
)

type IssueService struct{ *Deps }

func (s *IssueService) getIssue(ctx context.Context, id string) (*jirav1.Issue, error) {
	return readIssue(ctx, s.Store, id)
}

// ---- List / Get -------------------------------------------------------------------

func (s *IssueService) ListIssues(ctx context.Context, req *connect.Request[jirav1.ListIssuesRequest]) (*connect.Response[jirav1.ListIssuesResponse], error) {
	m := req.Msg
	if m.ProjectId == "" {
		return nil, errInvalid("project_id is required")
	}
	conds := []string{"i.project_id = ?"}
	args := []any{m.ProjectId}
	if m.SprintId != "" {
		conds, args = append(conds, "i.sprint_id = ?"), append(args, m.SprintId)
	}
	if m.BacklogOnly {
		conds = append(conds, "i.sprint_id IS NULL")
	}
	if m.EpicId != "" {
		conds, args = append(conds, "i.epic_id = ?"), append(args, m.EpicId)
	}
	if m.Type != jirav1.IssueType_ISSUE_TYPE_UNSPECIFIED {
		conds, args = append(conds, "i.type = ?"), append(args, issueTypeToDB(m.Type))
	}
	if m.Priority != jirav1.IssuePriority_ISSUE_PRIORITY_UNSPECIFIED {
		conds, args = append(conds, "i.priority = ?"), append(args, priorityToDB(m.Priority))
	}
	if m.StatusId != "" {
		conds, args = append(conds, "i.status_id = ?"), append(args, m.StatusId)
	}
	if m.OpenSprintsOnly {
		conds = append(conds, `(i.type = 'EPIC' OR i.sprint_id IS NULL OR i.sprint_id IN (SELECT id FROM sprints WHERE status <> 'CLOSED'))`)
	}
	order := "i.rank, i.created_at, i.id" // id makes offset pages deterministic: ranks repeat across sprints
	q := strings.TrimSpace(m.Search)
	if q != "" {
		like := "%" + strings.ToLower(escapeLike(q)) + "%"
		conds = append(conds, `(LOWER(i.title) LIKE ? ESCAPE '\' OR LOWER(i.key) LIKE ? ESCAPE '\')`)
		args = append(args, like, like)
	}
	// page_size 0 keeps the old "everything" behaviour; otherwise offset paging (issues move while a
	// client pages, so a keyset on rank would be no more stable).
	size := 0
	if m.PageSize != 0 {
		var err error
		if size, err = pageSize(m.PageSize, maxIssuePageSize); err != nil {
			return nil, err
		}
	}
	// The token carries a fingerprint of the filters, so a token from one query can't page through another.
	fp := listFingerprint(m)
	offset := 0
	if f, err := decodeToken(m.PageToken, "issues", 2); err != nil {
		return nil, err
	} else if f != nil {
		if offset, err = strconv.Atoi(f[0]); err != nil || offset < 0 || size == 0 || f[1] != fp {
			return nil, errInvalid("invalid page_token (it belongs to a different query)")
		}
	}
	suffix := "WHERE " + strings.Join(conds, " AND ")
	if q != "" && size > 0 {
		// Typing DEMO-1 must still find DEMO-1 when DEMO-10..19 would fill the page.
		suffix += " ORDER BY CASE WHEN LOWER(i.key) = ? THEN 0 ELSE 1 END, " + order
		args = append(args, strings.ToLower(q))
	} else {
		suffix += " ORDER BY " + order
	}
	if size > 0 {
		suffix += " LIMIT ? OFFSET ?"
		args = append(args, size+1, offset) // one extra row tells whether another page exists
	}
	list, err := queryIssues(ctx, s.Store, suffix, args...)
	if err != nil {
		return nil, errInternal(err)
	}
	out := &jirav1.ListIssuesResponse{Issues: list}
	if size > 0 && len(list) > size {
		out.Issues = list[:size]
		out.NextPageToken = encodeToken("issues", strconv.Itoa(offset+size), fp)
	}
	return connect.NewResponse(out), nil
}

// listFingerprint hashes a ListIssues request's filters (everything but the paging fields).
func listFingerprint(m *jirav1.ListIssuesRequest) string {
	c := proto.Clone(m).(*jirav1.ListIssuesRequest)
	c.PageSize, c.PageToken = 0, ""
	b, _ := proto.MarshalOptions{Deterministic: true}.Marshal(c)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func (s *IssueService) GetIssue(ctx context.Context, req *connect.Request[jirav1.GetIssueRequest]) (*connect.Response[jirav1.GetIssueResponse], error) {
	is, err := s.getIssue(ctx, req.Msg.Id)
	if err != nil {
		return nil, err
	}
	out := &jirav1.GetIssueResponse{Issue: is}

	if out.Subtasks, err = queryIssues(ctx, s.Store, `WHERE i.parent_id = ? ORDER BY i.rank, i.created_at`, is.Id); err != nil {
		return nil, errInternal(err)
	}

	if out.Comments, out.CommentsPageToken, err = s.listComments(ctx, is.Id, defaultPageSize, nil); err != nil {
		return nil, err
	}

	if out.Links, err = s.listLinks(ctx, is.Id); err != nil {
		return nil, err
	}

	if out.History, out.HistoryPageToken, err = s.listHistory(ctx, is.Id, defaultPageSize, nil); err != nil {
		return nil, err
	}
	return connect.NewResponse(out), nil
}

// requireIssue is a cheap NotFound check for RPCs that don't need the issue itself.
func (s *IssueService) requireIssue(ctx context.Context, id string) error {
	var n int
	if err := s.Store.QueryRow(ctx, `SELECT COUNT(*) FROM issues WHERE id = ?`, id).Scan(&n); err != nil {
		return errInternal(err)
	}
	if n == 0 {
		return errNotFound("issue")
	}
	return nil
}

// SearchIssues runs a semantic query against Vertex AI Search and returns the matching issues of one
// project, best match first. The index only supplies ranking; issue data always comes from the DB.
func (s *IssueService) SearchIssues(ctx context.Context, req *connect.Request[jirav1.SearchIssuesRequest]) (*connect.Response[jirav1.SearchIssuesResponse], error) {
	if s.Search == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("semantic search is not configured: set VERTEX_SEARCH_PROJECT and VERTEX_SEARCH_DATASTORE"))
	}
	q := strings.TrimSpace(req.Msg.Query)
	if utf8.RuneCountInString(q) > 200 {
		return nil, errInvalid("query is too long (max 200 characters)")
	}
	if req.Msg.ProjectId == "" || q == "" {
		return nil, errInvalid("project_id and query are required")
	}
	// Check the project first so a bogus id doesn't cost a paid call.
	if err := s.requireProject(ctx, req.Msg.ProjectId); err != nil {
		return nil, err
	}
	ids, err := s.Search.query(ctx, q, req.Msg.ProjectId)
	if err != nil {
		// The upstream error carries the project and data store ids; keep it in the log, not the response.
		log.Printf("semantic search: %v", err)
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("search is temporarily unavailable"))
	}
	out := &jirav1.SearchIssuesResponse{}
	if len(ids) == 0 {
		return connect.NewResponse(out), nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := []any{req.Msg.ProjectId}
	for _, id := range ids {
		args = append(args, id)
	}
	list, err := queryIssues(ctx, s.Store, `WHERE i.project_id = ? AND i.id IN (`+marks+`)`, args...)
	if err != nil {
		return nil, errInternal(err)
	}
	byID := make(map[string]*jirav1.Issue, len(list))
	for _, is := range list {
		byID[is.Id] = is
	}
	for _, id := range ids {
		if is, ok := byID[id]; ok {
			out.Issues = append(out.Issues, is)
		}
	}
	return connect.NewResponse(out), nil
}
