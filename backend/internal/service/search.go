package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
// the service account on Cloud Run). Methods are not nil-safe: callers check Deps.Search != nil first.
type Search struct {
	base string // .../dataStores/<id>
	http *http.Client
}

// apiError is a non-2xx reply from the Discovery Engine API.
type apiError struct {
	status int
	msg    string
}

func (e *apiError) Error() string { return e.msg }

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

// NewSearchWithClient targets an explicit base URL (.../dataStores/<id>); used by tests with a fake server.
func NewSearchWithClient(base string, c *http.Client) *Search { return &Search{base: base, http: c} }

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
		return nil, &apiError{status: resp.StatusCode, msg: fmt.Sprintf("discovery engine %s %s: %s: %s", method, path, resp.Status, strings.TrimSpace(string(out)))}
	}
	return out, nil
}

// searchPageSize caps semantic matches. The index has no relevance cutoff, so a query always returns
// up to this many hits, however weak; a small page limits how much noise that adds.
const searchPageSize = 10

// maxBodyRunes keeps one document under the API's size limit; the start of an issue is what matters most.
const maxBodyRunes = 20000

func truncateRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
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
	var ae *apiError
	if errors.As(err, &ae) && ae.status == http.StatusNotFound {
		return nil // never indexed or already gone: the goal state is reached
	}
	return err
}

// indexedDoc is one document as listed from the data store.
type indexedDoc struct{ ID, ProjectID string }

// listDocs returns every document in the data store, following pagination.
func (s *Search) listDocs(ctx context.Context) ([]indexedDoc, error) {
	var docs []indexedDoc
	token := ""
	for {
		path := "/branches/default_branch/documents?pageSize=1000"
		if token != "" {
			path += "&pageToken=" + url.QueryEscape(token)
		}
		out, err := s.do(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}
		var res struct {
			Documents []struct {
				ID         string `json:"id"`
				StructData struct {
					ProjectID string `json:"project_id"`
				} `json:"structData"`
			} `json:"documents"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := json.Unmarshal(out, &res); err != nil {
			return nil, err
		}
		for _, d := range res.Documents {
			if d.ID != "" {
				docs = append(docs, indexedDoc{d.ID, d.StructData.ProjectID})
			}
		}
		if res.NextPageToken == "" || res.NextPageToken == token {
			return docs, nil
		}
		token = res.NextPageToken
	}
}

// query returns matching issue IDs, best first.
func (s *Search) query(ctx context.Context, q, projectID string) ([]string, error) {
	body := map[string]any{"query": q, "pageSize": searchPageSize}
	// Scope to the project in the index so other projects' issues don't fill the page. IDs are UUIDs, but
	// quote defensively. If the data store schema doesn't allow filtering yet (a 400 that mentions the filter), retry unfiltered;
	// the SQL project filter in SearchIssues still keeps results correct. Other failures (auth, quota,
	// timeouts) are not retried, so they don't double the latency.
	body["filter"] = fmt.Sprintf("project_id: ANY(%q)", projectID)
	out, err := s.do(ctx, http.MethodPost, "/servingConfigs/default_search:search", body)
	if err != nil {
		var ae *apiError
		if !errors.As(err, &ae) || ae.status != http.StatusBadRequest || !strings.Contains(strings.ToLower(ae.msg), "filter") {
			return nil, err
		}
		log.Printf("semantic search: filtered query failed, retrying unfiltered: %v", err)
		delete(body, "filter")
		if out, err = s.do(ctx, http.MethodPost, "/servingConfigs/default_search:search", body); err != nil {
			return nil, err
		}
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

// One worker applies index updates. Pending ids are kept in a set, so repeated edits to one issue coalesce
// and nothing is ever dropped. Each job re-reads the issue from the DB, so the index converges on the latest
// state and a slow earlier job can never overwrite a newer one (or resurrect a deleted issue). A failed job
// is re-queued a couple of times after a delay, so one bad call never stalls the others.
func (d *Deps) startSyncWorker() {
	d.syncOnce.Do(func() {
		d.syncPending = map[string]struct{}{}
		d.syncRetries = map[string]int{}
		d.syncWake = make(chan struct{}, 1)
		go func() {
			for range d.syncWake {
				for {
					d.syncMu.Lock()
					var id string
					for k := range d.syncPending {
						id = k
						break
					}
					delete(d.syncPending, id)
					d.syncMu.Unlock()
					if id == "" {
						break
					}
					d.syncOne(id)
				}
			}
		}()
	})
}

func (d *Deps) syncOne(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	doc, err := d.loadIssueDoc(ctx, id)
	if err == nil {
		if doc == nil {
			err = d.Search.remove(ctx, id)
		} else {
			err = d.Search.upsert(ctx, *doc)
		}
	}
	d.syncMu.Lock()
	defer d.syncMu.Unlock()
	if err == nil {
		delete(d.syncRetries, id)
		return
	}
	d.syncRetries[id]++
	n := d.syncRetries[id]
	// Keep retrying with a capped backoff: with the startup reindex off, giving up would leave the index
	// stale until someone edits the issue again.
	delay := time.Duration(n) * 5 * time.Second
	if delay > 5*time.Minute {
		delay = 5 * time.Minute
	}
	log.Printf("search sync %s: attempt %d failed, retrying in %s: %v", id, n, delay, err)
	time.AfterFunc(delay, func() { d.SyncIssue(id) })
}

// SyncIssue queues a re-index of one issue. The worker re-reads the DB, so an issue that no longer exists
// is removed from the index: call it after deleting a row too.
func (d *Deps) SyncIssue(issueID string) {
	if d.Search == nil {
		return
	}
	d.startSyncWorker()
	d.syncMu.Lock()
	d.syncPending[issueID] = struct{}{}
	d.syncMu.Unlock()
	select {
	case d.syncWake <- struct{}{}:
	default: // a wake-up is already pending
	}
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
	doc.Body = truncateRunes(b.String(), maxBodyRunes)
	return &doc, rows.Err()
}

// ReindexAll queues every issue for the sync worker; run once in the background at startup so existing
// data is searchable. It also queues documents whose issue is gone (a delete whose de-index never landed),
// which the worker then removes; left alone they would pile up and take slots in the top-10 results.
// Only documents of projects in this database count as orphans: another deployment (say local dev)
// pointed at the same data store must not wipe the documents of a database it cannot see. The cost is
// that documents of a project whose delete never reached the index stay until removed by hand.
// Going through the worker keeps updates ordered with live edits, so a stale snapshot can never overwrite
// a newer upsert or resurrect a deleted issue.
func (d *Deps) ReindexAll(ctx context.Context) {
	// A partial id list would make live issues look orphaned below, so any read error stops the run.
	ids, err := d.ids(ctx, `SELECT id FROM issues`)
	if err != nil {
		log.Printf("search reindex: %v", err)
		return
	}
	inDB := map[string]bool{}
	for _, id := range ids {
		inDB[id] = true
	}
	for _, id := range ids {
		d.SyncIssue(id)
	}
	log.Printf("search reindex: queued %d issues", len(ids))

	pids, err := d.ids(ctx, `SELECT id FROM projects`)
	if err != nil {
		log.Printf("search reindex: %v", err)
		return
	}
	projects := map[string]bool{}
	for _, id := range pids {
		projects[id] = true
	}
	docs, err := d.Search.listDocs(ctx)
	if err != nil {
		log.Printf("search reindex: listing documents: %v", err)
		return
	}
	orphans := 0
	for _, doc := range docs {
		if !inDB[doc.ID] && projects[doc.ProjectID] {
			d.SyncIssue(doc.ID) // the worker re-reads the DB, finds no issue, and deletes the document
			orphans++
		}
	}
	if orphans > 0 {
		log.Printf("search reindex: removing %d orphaned documents", orphans)
	}
}

// ids runs a query returning one string column and collects it; any scan or iteration error fails it.
func (d *Deps) ids(ctx context.Context, query string) ([]string, error) {
	rows, err := d.Store.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
