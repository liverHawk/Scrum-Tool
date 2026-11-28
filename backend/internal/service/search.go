package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2/google"
)

// Search talks to a Vertex AI Search (Discovery Engine) data store over REST.
// Auth uses Application Default Credentials (gcloud auth application-default login locally,
// the service account on Cloud Run). Every method is safe on a nil receiver, so callers need no checks.
type Search struct {
	base string // .../dataStores/<id>
	http *http.Client
}

// NewSearch builds a client. location is usually "global".
func NewSearch(ctx context.Context, projectID, location, dataStoreID string) (*Search, error) {
	if location == "" {
		location = "global"
	}
	c, err := google.DefaultClient(ctx, "https://www.googleapis.com/auth/cloud-platform")
	if err != nil {
		return nil, fmt.Errorf("search credentials: %w", err)
	}
	c.Timeout = 15 * time.Second
	host := "discoveryengine.googleapis.com"
	if location != "global" {
		host = location + "-" + host
	}
	base := fmt.Sprintf("https://%s/v1/projects/%s/locations/%s/collections/default_collection/dataStores/%s",
		host, url.PathEscape(projectID), url.PathEscape(location), url.PathEscape(dataStoreID))
	return &Search{base: base, http: c}, nil
}

func (s *Search) do(ctx context.Context, method, path string, body any) ([]byte, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.base+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("discovery engine %s %s: %s: %s", method, path, resp.Status, strings.TrimSpace(string(out)))
	}
	return out, nil
}

// issueDoc is what gets indexed for one issue.
type issueDoc struct {
	ID        string
	ProjectID string
	Key       string
	Title     string
	Body      string // description + comments
}

func (s *Search) upsert(ctx context.Context, d issueDoc) error {
	doc := map[string]any{
		"id": d.ID,
		"structData": map[string]any{
			"project_id": d.ProjectID, "key": d.Key, "title": d.Title, "body": d.Body,
		},
	}
	_, err := s.do(ctx, http.MethodPatch, "/branches/default_branch/documents/"+url.PathEscape(d.ID)+"?allowMissing=true", doc)
	return err
}

func (s *Search) remove(ctx context.Context, id string) error {
	_, err := s.do(ctx, http.MethodDelete, "/branches/default_branch/documents/"+url.PathEscape(id), nil)
	return err
}

// query returns matching issue IDs, best first.
func (s *Search) query(ctx context.Context, q string) ([]string, error) {
	out, err := s.do(ctx, http.MethodPost, "/servingConfigs/default_search:search", map[string]any{"query": q, "pageSize": 30})
	if err != nil {
		return nil, err
	}
	var res struct {
		Results []struct {
			ID       string `json:"id"`
			Document struct {
				ID string `json:"id"`
			} `json:"document"`
		} `json:"results"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(res.Results))
	for _, r := range res.Results {
		id := r.Document.ID
		if id == "" {
			id = r.ID
		}
		if id != "" {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// ---- keeping the index in sync (best effort, never fails the request) ----------------

// Sync re-indexes one issue in the background. A missing issue is removed from the index.
func (d *Deps) SyncIssue(issueID string) {
	if d.Search == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		doc, err := d.loadIssueDoc(ctx, issueID)
		if err == nil && doc == nil {
			err = d.Search.remove(ctx, issueID)
		} else if err == nil {
			err = d.Search.upsert(ctx, *doc)
		}
		if err != nil {
			log.Printf("search sync %s: %v", issueID, err)
		}
	}()
}

// RemoveIssueFromIndex drops a deleted issue from the index.
func (d *Deps) RemoveIssueFromIndex(issueID string) {
	if d.Search == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := d.Search.remove(ctx, issueID); err != nil {
			log.Printf("search remove %s: %v", issueID, err)
		}
	}()
}

func (d *Deps) loadIssueDoc(ctx context.Context, id string) (*issueDoc, error) {
	var doc issueDoc
	var desc string
	err := d.Store.QueryRow(ctx, `SELECT id, project_id, key, title, COALESCE(description, '') FROM issues WHERE id = ?`, id).
		Scan(&doc.ID, &doc.ProjectID, &doc.Key, &doc.Title, &desc)
	if isNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := d.Store.Query(ctx, `SELECT body FROM comments WHERE issue_id = ? ORDER BY created_at`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var b strings.Builder
	b.WriteString(desc)
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		b.WriteString("\n\n")
		b.WriteString(c)
	}
	doc.Body = b.String()
	return &doc, rows.Err()
}

// ReindexAll pushes every issue; run once in the background at startup so existing data is searchable.
func (d *Deps) ReindexAll(ctx context.Context) {
	rows, err := d.Store.Query(ctx, `SELECT id FROM issues`)
	if err != nil {
		log.Printf("search reindex: %v", err)
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	n := 0
	for _, id := range ids {
		doc, err := d.loadIssueDoc(ctx, id)
		if err != nil || doc == nil {
			continue
		}
		if err := d.Search.upsert(ctx, *doc); err != nil {
			log.Printf("search reindex: %v (stopping)", err)
			return
		}
		n++
	}
	log.Printf("search reindex: %d issues indexed", n)
}
