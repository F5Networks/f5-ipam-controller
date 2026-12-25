package provider

import (
	"path/filepath"
	"testing"

	"github.com/F5Networks/f5-ipam-controller/pkg/provider/sqlite"
)

func newTestProvider(t *testing.T, dbFile string) (*IPAMProvider, sqlite.StoreProvider) {
	t.Helper()
	store := sqlite.NewStoreWithPath(dbFile)
	if store == nil {
		t.Fatal("unable to initialize sqlite store")
	}
	return &IPAMProvider{
		store:      store,
		ipamLabels: make(map[string]bool),
	}, store
}

func TestInitPersistsNewLabelAndAppliesRename(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "ipam.sqlite3")
	prov, store := newTestProvider(t, dbFile)

	if !prov.Init(Params{Range: `{"labelA":"192.0.2.10-192.0.2.11"}`}) {
		t.Fatal("Init failed for labelA")
	}
	if got := store.GetLabelMap()["labelA"]; got != "192.0.2.10-192.0.2.11" {
		t.Fatalf("expected labelA to be persisted with its range, got %q", got)
	}
	if got := prov.AllocateNextIPAddress("labelA", "ref-1"); got != "192.0.2.10" {
		t.Fatalf("expected labelA to allocate 192.0.2.10, got %q", got)
	}

	// Simulate a restart with labelA renamed to labelB on the same addresses.
	prov, store = newTestProvider(t, dbFile)
	if !prov.Init(Params{Range: `{"labelB":"192.0.2.10-192.0.2.11"}`}) {
		t.Fatal("Init failed for labelB")
	}
	labelMap := store.GetLabelMap()
	if _, ok := labelMap["labelA"]; ok {
		t.Fatalf("expected removed labelA to be cleaned up from the database, got %v", labelMap)
	}
	if got := labelMap["labelB"]; got != "192.0.2.10-192.0.2.11" {
		t.Fatalf("expected labelB to be persisted with its range, got %q", got)
	}
	if got := prov.AllocateNextIPAddress("labelB", "ref-2"); got != "192.0.2.10" {
		t.Fatalf("expected labelB to allocate 192.0.2.10, got %q", got)
	}
}

func TestInitReconcilesLabelMissingFromLabelMapOnShrink(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "ipam.sqlite3")
	prov, store := newTestProvider(t, dbFile)

	// Simulate a database created by v0.1.13: address rows exist for labelA but
	// AddLabel never persisted the label to label_map.
	store.InsertIPs([]string{"192.0.2.10", "192.0.2.11", "192.0.2.12", "192.0.2.13"}, "labelA")
	if got := store.GetLabelMap(); len(got) != 1 || got["labelA"] != "" {
		t.Fatalf("expected unpersisted labelA to be reported with an empty range, got %v", got)
	}

	if !prov.Init(Params{Range: `{"labelA":"192.0.2.10-192.0.2.11"}`}) {
		t.Fatal("Init failed for labelA")
	}
	if got := store.GetLabelMap()["labelA"]; got != "192.0.2.10-192.0.2.11" {
		t.Fatalf("expected labelA range to be reconciled, got %q", got)
	}
	if got := prov.AllocateNextIPAddress("labelA", "ref-1"); got != "192.0.2.10" {
		t.Fatalf("expected labelA to allocate 192.0.2.10, got %q", got)
	}
	if got := prov.AllocateNextIPAddress("labelA", "ref-2"); got != "192.0.2.11" {
		t.Fatalf("expected labelA to allocate 192.0.2.11, got %q", got)
	}
	if got := prov.AllocateNextIPAddress("labelA", "ref-3"); got != "" {
		t.Fatalf("expected no address outside the shrunk range, got %q", got)
	}
}

func TestInitRemovesOrphanedLabelMissingFromLabelMap(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "ipam.sqlite3")
	prov, store := newTestProvider(t, dbFile)

	// Simulate a database created by v0.1.13 where labelA was never persisted
	// to label_map and was then removed from --ip-range.
	store.InsertIPs([]string{"192.0.2.10", "192.0.2.11"}, "labelA")

	if !prov.Init(Params{Range: `{"labelB":"192.0.2.10-192.0.2.11"}`}) {
		t.Fatal("Init failed for labelB")
	}
	labelMap := store.GetLabelMap()
	if _, ok := labelMap["labelA"]; ok {
		t.Fatalf("expected orphaned labelA to be removed, got %v", labelMap)
	}
	if got := labelMap["labelB"]; got != "192.0.2.10-192.0.2.11" {
		t.Fatalf("expected labelB range to be persisted, got %q", got)
	}
	if got := prov.AllocateNextIPAddress("labelB", "ref-1"); got != "192.0.2.10" {
		t.Fatalf("expected labelB to allocate 192.0.2.10, got %q", got)
	}
	if got := prov.AllocateNextIPAddress("labelB", "ref-2"); got != "192.0.2.11" {
		t.Fatalf("expected labelB to allocate 192.0.2.11, got %q", got)
	}
}
