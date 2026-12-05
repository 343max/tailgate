package state

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/343max/tailgate/internal/model"
)

var testTime = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

func validTailnet() model.TailnetProfile {
	return model.TailnetProfile{
		ControlURL:     "https://headscale.example.com",
		Provider:       model.ProviderHeadscale,
		Name:           "example",
		MagicDNSSuffix: "tailnet.example.com",
		VerifiedAt:     testTime,
	}
}

func validHost(name string) model.Host {
	return model.Host{
		Name:             name,
		Upstream:         "http://127.0.0.1:8080",
		Access:           model.AccessPolicy{Mode: model.AccessMe},
		HTTPRedirect:     true,
		UpstreamInsecure: false,
		DesiredRunning:   true,
		LastPhase:        model.PhaseRunning,
		CreatedAt:        testTime,
	}
}

func validDoc() *model.State {
	st := model.NewState()
	st.Tailnet = validTailnet()
	st.Hosts = []model.Host{validHost("alpha")}
	return st
}

func newStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	return store
}

func TestSaveLoadRoundTrip(t *testing.T) {
	store := newStore(t)

	st := validDoc()
	st.Hosts[0].Access = model.AccessPolicy{
		Mode:  model.AccessUsers,
		Users: []string{"alice", "bob"},
	}
	st.Hosts[0].DesiredRunning = true
	st.Hosts[0].UpstreamInsecure = true
	st.Hosts[0].LastError = "previous failure"

	if err := store.Save(st); err != nil {
		t.Fatalf("Save() error: %v", err)
	}

	got, warnings, err := store.Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("Load() warnings = %v, want none", warnings)
	}
	if !reflect.DeepEqual(got, st) {
		t.Fatalf("Load() = %#v, want %#v", got, st)
	}

	raw, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatalf("read state file: %v", err)
	}
	if !strings.HasSuffix(string(raw), "\n") {
		t.Fatal("state file does not end with a newline")
	}
	if !strings.Contains(string(raw), "\n  \"version\":") {
		t.Fatalf("state file is not 2-space indented:\n%s", raw)
	}
}

func TestLoadMissingReturnsFreshState(t *testing.T) {
	store := newStore(t)

	st, warnings, err := store.Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if st == nil || st.Version != model.CurrentVersion {
		t.Fatalf("Load() state = %#v, want fresh version %d", st, model.CurrentVersion)
	}
	if len(warnings) != 0 {
		t.Fatalf("Load() warnings = %v, want none", warnings)
	}
}

func TestFileAndDirModes(t *testing.T) {
	store := newStore(t)
	if err := store.Save(validDoc()); err != nil {
		t.Fatalf("Save() error: %v", err)
	}

	fileInfo, err := os.Stat(store.Path())
	if err != nil {
		t.Fatalf("stat state file: %v", err)
	}
	if got := fileInfo.Mode().Perm(); got != 0o600 {
		t.Fatalf("state file mode = %o, want 600", got)
	}

	dirInfo, err := os.Stat(filepath.Dir(store.Path()))
	if err != nil {
		t.Fatalf("stat state dir: %v", err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Fatalf("state dir mode = %o, want 700", got)
	}
}

func TestCorruptJSONQuarantined(t *testing.T) {
	store := newStore(t)
	if err := os.WriteFile(store.Path(), []byte("{ this is not json"), 0o600); err != nil {
		t.Fatalf("write corrupt state: %v", err)
	}

	st, warnings, err := store.Load()
	if err != nil {
		t.Fatalf("Load() error = %v, want nil for corruption", err)
	}
	if st == nil || st.Version != model.CurrentVersion {
		t.Fatalf("Load() state = %#v, want fresh state", st)
	}
	if len(warnings) != 1 {
		t.Fatalf("Load() warnings = %v, want exactly one", warnings)
	}

	if _, err := os.Stat(store.Path()); !os.IsNotExist(err) {
		t.Fatalf("original state file still present (stat err = %v)", err)
	}
	matches, err := filepath.Glob(store.Path() + ".corrupt-*")
	if err != nil {
		t.Fatalf("glob corrupt files: %v", err)
	}
	if len(matches) != 1 {
		t.Fatalf("corrupt files = %v, want exactly one", matches)
	}
	if data, err := os.ReadFile(matches[0]); err != nil || !strings.Contains(string(data), "this is not json") {
		t.Fatalf("quarantined file contents = %q, err = %v", data, err)
	}
}

func TestInvalidJSONDocumentQuarantined(t *testing.T) {
	store := newStore(t)
	// Valid JSON that unmarshals but fails model validation.
	if err := os.WriteFile(store.Path(), []byte(`{"version":2}`), 0o600); err != nil {
		t.Fatalf("write invalid state: %v", err)
	}

	st, warnings, err := store.Load()
	if err != nil {
		t.Fatalf("Load() error = %v, want nil for invalid document", err)
	}
	if st == nil || st.Version != model.CurrentVersion {
		t.Fatalf("Load() state = %#v, want fresh state", st)
	}
	if len(warnings) != 1 {
		t.Fatalf("Load() warnings = %v, want exactly one", warnings)
	}
	if matches, _ := filepath.Glob(store.Path() + ".corrupt-*"); len(matches) != 1 {
		t.Fatalf("corrupt files = %v, want exactly one", matches)
	}
}

func TestSaveRejectsInvalidState(t *testing.T) {
	t.Run("version", func(t *testing.T) {
		store := newStore(t)
		st := validDoc()
		st.Version = 2

		if err := store.Save(st); err == nil {
			t.Fatal("Save(invalid version) = nil, want error")
		}
		if _, err := os.Stat(store.Path()); !os.IsNotExist(err) {
			t.Fatalf("invalid state was written (stat err = %v)", err)
		}
	})

	t.Run("duplicate host names", func(t *testing.T) {
		store := newStore(t)
		st := validDoc()
		st.Hosts = append(st.Hosts, validHost("alpha"))

		if err := store.Save(st); err == nil {
			t.Fatal("Save(duplicate hosts) = nil, want error")
		}
		if _, err := os.Stat(store.Path()); !os.IsNotExist(err) {
			t.Fatalf("invalid state was written (stat err = %v)", err)
		}
	})

	t.Run("does not overwrite existing", func(t *testing.T) {
		store := newStore(t)
		if err := store.Save(validDoc()); err != nil {
			t.Fatalf("Save(valid) error: %v", err)
		}
		before, err := os.ReadFile(store.Path())
		if err != nil {
			t.Fatalf("read state file: %v", err)
		}

		bad := validDoc()
		bad.Hosts[0].Upstream = ""
		if err := store.Save(bad); err == nil {
			t.Fatal("Save(invalid host) = nil, want error")
		}

		after, err := os.ReadFile(store.Path())
		if err != nil {
			t.Fatalf("read state file after rejected save: %v", err)
		}
		if string(before) != string(after) {
			t.Fatal("rejected Save modified the state file")
		}
	})
}

func TestMutate(t *testing.T) {
	t.Run("persists the result", func(t *testing.T) {
		store := newStore(t)
		st, err := store.Mutate(func(st *model.State) error {
			st.Tailnet = validTailnet()
			return st.UpsertHost(validHost("alpha"))
		})
		if err != nil {
			t.Fatalf("Mutate() error: %v", err)
		}
		if st == nil || len(st.Hosts) != 1 || st.Hosts[0].Name != "alpha" {
			t.Fatalf("Mutate() state = %#v", st)
		}

		loaded, _, err := store.Load()
		if err != nil {
			t.Fatalf("Load() after Mutate() error: %v", err)
		}
		if len(loaded.Hosts) != 1 || loaded.Hosts[0].Name != "alpha" {
			t.Fatalf("Load() hosts = %#v, want alpha", loaded.Hosts)
		}
	})

	t.Run("corrupt file is ignored", func(t *testing.T) {
		store := newStore(t)
		if err := os.WriteFile(store.Path(), []byte("not json"), 0o600); err != nil {
			t.Fatalf("write corrupt state: %v", err)
		}

		if _, err := store.Mutate(func(st *model.State) error {
			st.Tailnet = validTailnet()
			return st.UpsertHost(validHost("alpha"))
		}); err != nil {
			t.Fatalf("Mutate() over corrupt file error: %v", err)
		}
	})

	t.Run("callback error leaves file unchanged", func(t *testing.T) {
		store := newStore(t)
		if err := store.Save(validDoc()); err != nil {
			t.Fatalf("Save() error: %v", err)
		}
		before, err := os.ReadFile(store.Path())
		if err != nil {
			t.Fatalf("read state file: %v", err)
		}

		wantErr := errors.New("nope")
		if _, err := store.Mutate(func(st *model.State) error {
			st.Hosts = nil
			return wantErr
		}); !errors.Is(err, wantErr) {
			t.Fatalf("Mutate() error = %v, want %v", err, wantErr)
		}

		after, err := os.ReadFile(store.Path())
		if err != nil {
			t.Fatalf("read state file: %v", err)
		}
		if string(before) != string(after) {
			t.Fatal("failed Mutate modified the state file")
		}
	})
}

func TestDefaultDir(t *testing.T) {
	dir, err := DefaultDir()
	if err != nil {
		t.Fatalf("DefaultDir() error: %v", err)
	}
	wantSuffix := filepath.Join("Library", "Application Support", "de.343max.tailgate")
	if !strings.HasSuffix(dir, wantSuffix) {
		t.Fatalf("DefaultDir() = %q, want suffix %q", dir, wantSuffix)
	}
	if !filepath.IsAbs(dir) {
		t.Fatalf("DefaultDir() = %q, want an absolute path", dir)
	}
}
