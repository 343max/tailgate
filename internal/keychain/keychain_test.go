package keychain

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

// call records one fake Runner invocation.
type call struct {
	name  string
	args  []string
	stdin string
}

type fakeRunner struct {
	calls  []call
	stdout string
	stderr string
	err    error
}

func (f *fakeRunner) run(name string, args []string, stdin string) (string, string, error) {
	f.calls = append(f.calls, call{name: name, args: append([]string(nil), args...), stdin: stdin})
	return f.stdout, f.stderr, f.err
}

func (f *fakeRunner) last(t *testing.T) call {
	t.Helper()
	if len(f.calls) == 0 {
		t.Fatal("runner was not called")
	}
	return f.calls[len(f.calls)-1]
}

// fakeExitError mimics *exec.ExitError without running a process.
type fakeExitError struct{ code int }

func (e fakeExitError) Error() string { return "exit status " + strconv.Itoa(e.code) }
func (e fakeExitError) ExitCode() int { return e.code }

func newFakeStore(t *testing.T, f *fakeRunner) *Store {
	t.Helper()
	return New(WithRunner(f.run))
}

func TestSetUsesStdinAndKeepsSecretOutOfArgs(t *testing.T) {
	const secret = "hskey-auth-9fad3fad3fad3fad"
	f := &fakeRunner{}
	s := newFakeStore(t, f)

	if err := s.Set(secret); err != nil {
		t.Fatalf("Set() error: %v", err)
	}
	c := f.last(t)

	if want := secret + "\n" + secret + "\n"; c.stdin != want {
		t.Fatalf("stdin = %q, want %q", c.stdin, want)
	}
	for _, arg := range c.args {
		if strings.Contains(arg, secret) {
			t.Fatalf("secret leaked into args: %q", c.args)
		}
	}
	if got := c.args[len(c.args)-1]; got != "-w" {
		t.Fatalf("last arg = %q, want -w", got)
	}
}

func TestSetIncludesTrustedPathsBeforePasswordFlag(t *testing.T) {
	f := &fakeRunner{}
	s := New(
		WithRunner(f.run),
		WithService("svc"),
		WithAccount("acct"),
		WithTrustedPaths("/usr/bin/tailgate", "", "/usr/local/bin/tailgate"),
	)

	if err := s.Set("secret-value"); err != nil {
		t.Fatalf("Set() error: %v", err)
	}
	args := f.last(t).args

	if want := "add-generic-password"; args[0] != want {
		t.Fatalf("args[0] = %q, want %q", args[0], want)
	}
	var trusted []string
	for i, arg := range args {
		if arg == "-T" && i+1 < len(args) {
			trusted = append(trusted, args[i+1])
		}
	}
	if want := []string{"/usr/bin/tailgate", "/usr/local/bin/tailgate"}; !equal(trusted, want) {
		t.Fatalf("trusted paths = %v, want %v", trusted, want)
	}
	if got := args[len(args)-1]; got != "-w" {
		t.Fatalf("last arg = %q, want -w", got)
	}
}

func TestSetRejectsEmptySecretWithoutRunning(t *testing.T) {
	f := &fakeRunner{}
	s := newFakeStore(t, f)

	if err := s.Set(""); err == nil {
		t.Fatal("Set(\"\") = nil error, want failure")
	}
	if len(f.calls) != 0 {
		t.Fatalf("runner called %d times for empty secret, want 0", len(f.calls))
	}
}

func TestGetTrimsOutput(t *testing.T) {
	f := &fakeRunner{stdout: "hskey-auth-abc123  \r\n"}
	s := newFakeStore(t, f)

	key, err := s.Get()
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}
	if want := "hskey-auth-abc123"; key != want {
		t.Fatalf("key = %q, want %q", key, want)
	}
	c := f.last(t)
	wantArgs := []string{"find-generic-password", "-a", DefaultAccount, "-s", DefaultService, "-w"}
	if !equal(c.args, wantArgs) {
		t.Fatalf("args = %v, want %v", c.args, wantArgs)
	}
}

func TestGetNotFoundByExitCode(t *testing.T) {
	f := &fakeRunner{err: fakeExitError{code: 44}}
	s := newFakeStore(t, f)

	if _, err := s.Get(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get() error = %v, want ErrNotFound", err)
	}
}

func TestGetNotFoundByStderr(t *testing.T) {
	f := &fakeRunner{
		err:    fakeExitError{code: 1},
		stderr: "security: SecKeychainSearchCopyNext: The specified item could not be found in the keychain.\n",
	}
	s := newFakeStore(t, f)

	if _, err := s.Get(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get() error = %v, want ErrNotFound", err)
	}
}

func TestGetEmptyOutputIsNotFound(t *testing.T) {
	f := &fakeRunner{stdout: "\n"}
	s := newFakeStore(t, f)

	if _, err := s.Get(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get() error = %v, want ErrNotFound", err)
	}
}

func TestDeleteIsIdempotentWhenMissing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stderr string
		err    error
	}{
		{name: "exit code", err: fakeExitError{code: 44}},
		{name: "stderr", err: fakeExitError{code: 1}, stderr: "The specified item could not be found in the keychain."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeRunner{err: tc.err, stderr: tc.stderr}
			s := newFakeStore(t, f)

			if err := s.Delete(); err != nil {
				t.Fatalf("Delete() error = %v, want nil", err)
			}
			wantArgs := []string{"delete-generic-password", "-a", DefaultAccount, "-s", DefaultService}
			if !equal(f.last(t).args, wantArgs) {
				t.Fatalf("args = %v, want %v", f.last(t).args, wantArgs)
			}
		})
	}
}

func TestErrorsIncludeLastNonEmptyStderrLine(t *testing.T) {
	f := &fakeRunner{
		err:    fakeExitError{code: 1},
		stderr: "first line\nboom: access denied\n\n",
	}
	s := newFakeStore(t, f)

	_, err := s.Get()
	if err == nil {
		t.Fatal("Get() = nil error, want failure")
	}
	msg := err.Error()
	for _, want := range []string{"keychain get", "exit status 1", "boom: access denied"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error %q missing %q", msg, want)
		}
	}
	if strings.Contains(msg, "first line") {
		t.Fatalf("error %q includes a non-final stderr line", msg)
	}
}

func TestMaskHidesSecret(t *testing.T) {
	for _, tc := range []struct{ key, want string }{
		{"hskey-auth-9fad", "hskey-auth…"},
		{"tskey-auth-k123", "tskey-auth…"},
		{"hskey-auth-9fad-SECRETSECRET", "hskey-auth-9fad…"},
		{"tskey-auth-k123-SECRETSECRET", "tskey-auth-k123…"},
		{"abcd1234", "abcd…"},
		{"abcdefghijklmnop", "abcdefghijkl…"},
		{"abc", "…"},
	} {
		got := Mask(tc.key)
		if got != tc.want {
			t.Errorf("Mask(%q) = %q, want %q", tc.key, got, tc.want)
		}
		if got == tc.key {
			t.Errorf("Mask(%q) = %q exposes the full key", tc.key, got)
		}
		if strings.Contains(got, "SECRET") {
			t.Errorf("Mask(%q) = %q includes the secret segment", tc.key, got)
		}
	}
}

func TestStatusPresentAndAbsent(t *testing.T) {
	t.Run("present", func(t *testing.T) {
		f := &fakeRunner{stdout: "tskey-auth-k123-SECRETSECRET\n"}
		s := newFakeStore(t, f)

		present, masked, err := s.Status()
		if err != nil {
			t.Fatalf("Status() error: %v", err)
		}
		if !present {
			t.Fatal("Status() present = false, want true")
		}
		if want := "tskey-auth-k123…"; masked != want {
			t.Fatalf("Status() masked = %q, want %q", masked, want)
		}
	})

	t.Run("absent", func(t *testing.T) {
		f := &fakeRunner{err: fakeExitError{code: 44}}
		s := newFakeStore(t, f)

		present, masked, err := s.Status()
		if err != nil {
			t.Fatalf("Status() error: %v", err)
		}
		if present || masked != "" {
			t.Fatalf("Status() = (%v, %q), want (false, \"\")", present, masked)
		}
	})
}

func TestExists(t *testing.T) {
	t.Run("present", func(t *testing.T) {
		f := &fakeRunner{stdout: "key\n"}
		s := newFakeStore(t, f)
		ok, err := s.Exists()
		if err != nil || !ok {
			t.Fatalf("Exists() = (%v, %v), want (true, nil)", ok, err)
		}
	})
	t.Run("absent", func(t *testing.T) {
		f := &fakeRunner{err: fakeExitError{code: 44}}
		s := newFakeStore(t, f)
		ok, err := s.Exists()
		if err != nil || ok {
			t.Fatalf("Exists() = (%v, %v), want (false, nil)", ok, err)
		}
	})
}

func TestNewDefaults(t *testing.T) {
	s := New()
	if s.Service != DefaultService || s.Account != DefaultAccount {
		t.Fatalf("defaults = %q/%q, want %q/%q", s.Service, s.Account, DefaultService, DefaultAccount)
	}
	if s.SecurityPath != "/usr/bin/security" {
		t.Fatalf("SecurityPath = %q, want /usr/bin/security", s.SecurityPath)
	}
	if s.Run == nil {
		t.Fatal("Run is nil, want default runner")
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
