package sqlite

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

func newTestStore(t *testing.T) *DBStore {
	t.Helper()
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(t.TempDir(), "ipam.sqlite3"))
	if err != nil {
		t.Fatalf("unable to open test database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := &DBStore{db: db}
	if !store.CreateTables() {
		t.Fatal("unable to create tables")
	}
	return store
}

func countLabelRows(t *testing.T, store *DBStore, label string) int {
	t.Helper()
	var count int
	if err := store.db.QueryRow("SELECT COUNT(*) FROM label_map WHERE ipam_label=?", label).Scan(&count); err != nil {
		t.Fatalf("unable to count label_map rows: %v", err)
	}
	return count
}

func TestAddLabelPersistsAndUpdates(t *testing.T) {
	store := newTestStore(t)

	if !store.AddLabel("labelA", "192.0.2.10-192.0.2.11") {
		t.Fatal("AddLabel failed for a new label")
	}
	if got := countLabelRows(t, store, "labelA"); got != 1 {
		t.Fatalf("expected 1 label_map row for new label, got %d", got)
	}
	if got := store.GetLabelMap()["labelA"]; got != "192.0.2.10-192.0.2.11" {
		t.Fatalf("expected persisted range %q, got %q", "192.0.2.10-192.0.2.11", got)
	}

	if !store.AddLabel("labelA", "192.0.2.10-192.0.2.12") {
		t.Fatal("AddLabel failed when updating an existing label")
	}
	if got := countLabelRows(t, store, "labelA"); got != 1 {
		t.Fatalf("expected 1 label_map row after update, got %d", got)
	}
	if got := store.GetLabelMap()["labelA"]; got != "192.0.2.10-192.0.2.12" {
		t.Fatalf("expected updated range %q, got %q", "192.0.2.10-192.0.2.12", got)
	}

	if !store.AddLabel("labelA", "192.0.2.10-192.0.2.12") {
		t.Fatal("AddLabel failed with an unchanged range")
	}
	if got := countLabelRows(t, store, "labelA"); got != 1 {
		t.Fatalf("expected 1 label_map row after no-op update, got %d", got)
	}
}

func TestGetLabelMapIncludesLabelsMissingFromLabelMap(t *testing.T) {
	store := newTestStore(t)

	store.InsertIPs([]string{"192.0.2.10", "192.0.2.11"}, "labelA")

	labelMap := store.GetLabelMap()
	rangeValue, ok := labelMap["labelA"]
	if !ok {
		t.Fatalf("expected orphaned label to be reported by GetLabelMap, got %v", labelMap)
	}
	if rangeValue != "" {
		t.Fatalf("expected empty range for orphaned label, got %q", rangeValue)
	}
}
