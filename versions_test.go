package fluxsend

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestListFileVersionsPreservesOpaqueCursor(t *testing.T) {
	const cursor = "opaque+2/next=="
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("limit"); got != "2" {
			t.Errorf("limit = %q", got)
		}
		if got := r.URL.Query().Get("cursor"); got != cursor {
			t.Errorf("cursor = %q", got)
		}
		if got := r.Header.Get("X-API-Key"); got != "key" {
			t.Errorf("X-API-Key = %q", got)
		}
		io.WriteString(w, `{"status":200,"response":{"versions":[{"id":"version-3","file_id":"42","version_number":3,"size":30,"checksum":"abc","is_current":true}],"next_cursor":"opaque+2/next=="}}`)
	}))
	defer server.Close()
	client := mustTestClient(t, server, "key")

	page, err := client.ListPersonalFileVersions(context.Background(), 42, 2, cursor)
	if err != nil {
		t.Fatal(err)
	}
	if page.NextCursor != cursor || len(page.Versions) != 1 {
		t.Fatalf("page = %+v", page)
	}
	if page.Versions[0].ID != "version-3" || page.Versions[0].VersionNumber != 3 || page.Versions[0].FileID != "42" {
		t.Fatalf("version = %+v", page.Versions[0])
	}
}

func TestListWorkspaceFileVersionsUsesOpaquePathIDs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		want := "/api/workspaces/workspace%20one/files/file%2Fone/versions"
		if r.RequestURI != want+"?limit=25" {
			t.Errorf("request URI = %q", r.RequestURI)
		}
		io.WriteString(w, `{"status":200,"response":{"versions":[],"next_cursor":"next"}}`)
	}))
	defer server.Close()
	client := mustTestClient(t, server, "key")

	page, err := client.ListWorkspaceFileVersions(context.Background(), "workspace one", "file/one", 25, "")
	if err != nil {
		t.Fatal(err)
	}
	if page.NextCursor != "next" {
		t.Fatalf("next cursor = %q", page.NextCursor)
	}
}

func TestDownloadPersonalFileVersionStreamsWithoutLeakingAPIKey(t *testing.T) {
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-API-Key"); got != "" {
			t.Errorf("storage received API key %q", got)
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		io.WriteString(w, "retained bytes")
	}))
	defer storage.Close()

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/files/42/versions/version-1/download" || r.URL.Query().Get("mode") != "inline" {
			t.Errorf("request = %s %s", r.Method, r.RequestURI)
		}
		if got := r.Header.Get("X-API-Key"); got != "key" {
			t.Errorf("API request key = %q", got)
		}
		http.Redirect(w, r, storage.URL+"/signed-object", http.StatusFound)
	}))
	defer api.Close()
	client := mustTestClient(t, api, "key")

	download, err := client.DownloadPersonalFileVersion(context.Background(), 42, "version-1", "inline")
	if err != nil {
		t.Fatal(err)
	}
	defer download.Body.Close()
	body, err := io.ReadAll(download.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "retained bytes" || download.StatusCode != http.StatusOK {
		t.Fatalf("download = %d %q", download.StatusCode, body)
	}
}

func TestDownloadWorkspaceFileVersionStreams(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/workspaces/ws-1/files/file-1/versions/version-1/download" || r.URL.Query().Get("mode") != "download" {
			t.Errorf("request = %s %s", r.Method, r.RequestURI)
		}
		io.WriteString(w, "workspace bytes")
	}))
	defer server.Close()
	client := mustTestClient(t, server, "key")

	download, err := client.DownloadWorkspaceFileVersion(context.Background(), "ws-1", "file-1", "version-1", "download")
	if err != nil {
		t.Fatal(err)
	}
	defer download.Body.Close()
	body, err := io.ReadAll(download.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "workspace bytes" {
		t.Fatalf("body = %q", body)
	}
}

func TestVersionConflictsQuotaAndErrors(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		message string
		kind    error
		call    func(*Client) error
	}{
		{
			name: "conflict", status: http.StatusConflict, message: "version_conflict", kind: ErrConflict,
			call: func(c *Client) error {
				_, err := c.RestorePersonalFileVersion(context.Background(), 42, "version-1", RestoreFileVersionRequest{ExpectedCurrentVersionID: "version-2"})
				return err
			},
		},
		{
			name: "quota", status: http.StatusTooManyRequests, message: "storage_quota_exceeded", kind: ErrQuotaExceeded,
			call: func(c *Client) error {
				_, err := c.RestoreWorkspaceFileVersion(context.Background(), "ws", "file", "version-1", RestoreFileVersionRequest{ExpectedCurrentVersionID: "version-2"})
				return err
			},
		},
		{
			name: "validation", status: http.StatusBadRequest, message: "invalid_cursor", kind: ErrValidation,
			call: func(c *Client) error {
				_, err := c.ListPersonalFileVersions(context.Background(), 42, 10, "bad cursor")
				return err
			},
		},
		{
			name: "authentication", status: http.StatusUnauthorized, message: "unauthorized", kind: ErrAuthentication,
			call: func(c *Client) error {
				_, err := c.GetPersonalFileVersion(context.Background(), 42, "version-1")
				return err
			},
		},
		{
			name: "not found", status: http.StatusNotFound, message: "version_not_found", kind: ErrNotFound,
			call: func(c *Client) error {
				_, err := c.GetWorkspaceFileVersion(context.Background(), "ws", "file", "version-1")
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				if r.Method == http.MethodPost {
					var body RestoreFileVersionRequest
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("decode restore body: %v", err)
					}
					if body.ExpectedCurrentVersionID != "version-2" {
						t.Errorf("expected current version = %q", body.ExpectedCurrentVersionID)
					}
				}
				w.WriteHeader(tt.status)
				io.WriteString(w, `{"status":`+strconv.Itoa(tt.status)+`,"msg":`+jsonString(tt.message)+`}`)
			}))
			defer server.Close()
			client := mustTestClient(t, server, "key")

			err := tt.call(client)
			if !errors.Is(err, tt.kind) {
				t.Fatalf("error = %v, want %v", err, tt.kind)
			}
			if attempts.Load() != 1 {
				t.Fatalf("attempts = %d, want 1", attempts.Load())
			}
			if tt.kind == ErrQuotaExceeded && !errors.Is(err, ErrRateLimit) {
				t.Fatalf("quota error lost rate-limit compatibility: %v", err)
			}
		})
	}
}

func TestRestoreAndDeleteAreNeverRetried(t *testing.T) {
	tests := []struct {
		name string
		call func(*Client) error
	}{
		{
			name: "restore",
			call: func(c *Client) error {
				_, err := c.RestorePersonalFileVersion(context.Background(), 42, "version-1", RestoreFileVersionRequest{ExpectedCurrentVersionID: "version-2"})
				return err
			},
		},
		{
			name: "delete",
			call: func(c *Client) error {
				_, err := c.DeleteWorkspaceFileVersion(context.Background(), "ws", "file", "version-1")
				return err
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				w.WriteHeader(http.StatusServiceUnavailable)
				io.WriteString(w, `{"status":503,"msg":"service_unavailable"}`)
			}))
			defer server.Close()

			err := tt.call(mustTestClient(t, server, "key"))
			if !errors.Is(err, ErrServer) {
				t.Fatalf("error = %v, want server error", err)
			}
			if attempts.Load() != 1 {
				t.Fatalf("attempts = %d, want 1", attempts.Load())
			}
		})
	}
}

func TestDeleteFileVersionReturnsDeletedID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/api/workspaces/ws/files/file/versions/version-1" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		io.WriteString(w, `{"status":200,"response":{"version_id":"version-1"}}`)
	}))
	defer server.Close()
	client := mustTestClient(t, server, "key")

	deleted, err := client.DeleteWorkspaceFileVersion(context.Background(), "ws", "file", "version-1")
	if err != nil {
		t.Fatal(err)
	}
	if deleted.VersionID != "version-1" {
		t.Fatalf("deleted = %+v", deleted)
	}
}

func TestCommentUpdateCanClearAndRetentionDistinguishesInheritance(t *testing.T) {
	bodies := make(chan map[string]any, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
			return
		}
		bodies <- body
		switch r.URL.Path {
		case "/api/files/42/versions/version-1":
			io.WriteString(w, `{"status":200,"response":{"id":"version-1","comment":""}}`)
		case "/api/workspaces/ws/retention":
			io.WriteString(w, `{"status":200,"response":{"max_file_versions":null,"version_retention_seconds":604800,"plan_version_retention_seconds":604800}}`)
		default:
			t.Errorf("path = %q", r.URL.Path)
		}
	}))
	defer server.Close()
	client := mustTestClient(t, server, "key")

	if _, err := client.UpdatePersonalFileVersionComment(context.Background(), 42, "version-1", UpdateFileVersionCommentRequest{}); err != nil {
		t.Fatal(err)
	}
	if body := <-bodies; body["comment"] != "" {
		t.Fatalf("clear-comment body = %#v", body)
	}

	if _, err := client.UpdateWorkspaceRetention(context.Background(), "ws", WorkspaceRetentionUpdateRequest{}); err != nil {
		t.Fatal(err)
	}
	if body := <-bodies; len(body) != 0 {
		t.Fatalf("omitted-retention body = %#v", body)
	}

	result, err := client.UpdateWorkspaceRetention(context.Background(), "ws", WorkspaceRetentionUpdateRequest{
		MaxFileVersions:         OptionalNull[int64](),
		VersionRetentionSeconds: OptionalNull[int64](),
	})
	if err != nil {
		t.Fatal(err)
	}
	if body := <-bodies; len(body) != 2 || body["max_file_versions"] != nil || body["version_retention_seconds"] != nil {
		t.Fatalf("inherit-retention body = %#v", body)
	}
	if result.MaxFileVersions != nil || result.VersionRetentionSeconds != 604800 {
		t.Fatalf("retention result = %+v", result)
	}

	if _, err := client.UpdateWorkspaceRetention(context.Background(), "ws", WorkspaceRetentionUpdateRequest{
		MaxFileVersions:         OptionalValue[int64](25),
		VersionRetentionSeconds: OptionalValue[int64](86400),
	}); err != nil {
		t.Fatal(err)
	}
	if body := <-bodies; body["max_file_versions"] != float64(25) || body["version_retention_seconds"] != float64(86400) {
		t.Fatalf("bounded-retention body = %#v", body)
	}
}

func TestShareCreationSendsOptionalPinnedVersion(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode share body: %v", err)
			return
		}
		if body["version_id"] != "version-1" {
			t.Errorf("version_id = %#v", body["version_id"])
		}
		switch r.URL.Path {
		case "/api/files/quick_share":
			io.WriteString(w, `{"status":200,"response":{"sharing_token":"token","pinned_version_id":"version-1","pinned_version_number":1}}`)
		case "/api/files/share":
			io.WriteString(w, `{"status":200,"response":{"sharing_info":[{"sharing_token":"token","pinned_version_id":"version-1","pinned_version_number":1}]}}`)
		default:
			t.Errorf("path = %q", r.URL.Path)
		}
	}))
	defer server.Close()
	client := mustTestClient(t, server, "key")

	quick, err := client.CreateQuickShare(context.Background(), QuickShareRequest{
		Object: "report.pdf", Duration: "1h", VersionID: "version-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if quick.PinnedVersionID != "version-1" || quick.PinnedVersionNumber != 1 {
		t.Fatalf("quick share = %+v", quick)
	}

	shared, err := client.ShareFiles(context.Background(), ShareRequest{
		Email: "recipient@example.com", Objects: []string{"report.pdf"}, Duration: "1h", VersionID: "version-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(shared.SharingInfo) != 1 || shared.SharingInfo[0].PinnedVersionID != "version-1" {
		t.Fatalf("shared = %+v", shared)
	}
	if requests != 2 {
		t.Fatalf("requests = %d, want 2", requests)
	}
}

func TestPublicVersionModelsExcludeStorageLocations(t *testing.T) {
	for _, value := range []any{FileVersionResult{}, FileVersionPage{}, FileVersionDeletedResponseData{}} {
		typ := reflect.TypeOf(value)
		for i := range typ.NumField() {
			name := strings.ToLower(typ.Field(i).Name)
			for _, forbidden := range []string{"storagekey", "bucket", "objectkey", "credential", "secret"} {
				if strings.Contains(name, forbidden) {
					t.Fatalf("%s exposes forbidden field %s", typ.Name(), typ.Field(i).Name)
				}
			}
		}
	}
}

func jsonString(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}
