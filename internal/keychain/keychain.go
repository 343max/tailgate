// Package keychain stores the personal Tailgate auth key in the macOS login
// Keychain via /usr/bin/security. The secret only ever travels over stdin:
// it is never part of argv, and errors never include command output that
// could hold it.
package keychain

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

const (
	DefaultService = "de.343max.tailgate"
	DefaultAccount = "personal-authkey"

	defaultSecurityPath = "/usr/bin/security"
)

// ErrNotFound reports that the Keychain holds no item for the service/account.
var ErrNotFound = errors.New("keychain item not found")

// Runner executes a command with optional stdin and returns stdout and stderr
// separately. Errors from the default runner are *exec.ExitError values.
type Runner func(name string, args []string, stdin string) (stdout string, stderr string, err error)

// Store is a handle to one generic-password Keychain item.
type Store struct {
	Service      string
	Account      string
	SecurityPath string
	TrustedPaths []string
	Run          Runner
}

// Option customizes a Store built by New.
type Option func(*Store)

func WithService(service string) Option   { return func(s *Store) { s.Service = service } }
func WithAccount(account string) Option   { return func(s *Store) { s.Account = account } }
func WithSecurityPath(path string) Option { return func(s *Store) { s.SecurityPath = path } }
func WithRunner(r Runner) Option          { return func(s *Store) { s.Run = r } }
func WithTrustedPaths(paths ...string) Option {
	return func(s *Store) { s.TrustedPaths = append([]string(nil), paths...) }
}

// New returns a Store with production defaults unless overridden.
func New(opts ...Option) *Store {
	s := &Store{
		Service:      DefaultService,
		Account:      DefaultAccount,
		SecurityPath: defaultSecurityPath,
		Run:          runCommand,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// runCommand is the default Runner. It preserves *exec.ExitError so callers
// can inspect the exit code.
func runCommand(name string, args []string, stdin string) (string, string, error) {
	cmd := exec.Command(name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func (s *Store) runner() Runner {
	if s.Run != nil {
		return s.Run
	}
	return runCommand
}

func (s *Store) securityPath() string {
	if s.SecurityPath != "" {
		return s.SecurityPath
	}
	return defaultSecurityPath
}

// Get returns the stored auth key.
func (s *Store) Get() (string, error) {
	stdout, stderr, err := s.runner()(s.securityPath(), []string{
		"find-generic-password", "-a", s.Account, "-s", s.Service, "-w",
	}, "")
	if err != nil {
		if isNotFound(stderr, err) {
			return "", ErrNotFound
		}
		return "", commandError("keychain get", err, stderr)
	}
	key := strings.TrimRight(stdout, " \t\r\n")
	if key == "" {
		return "", ErrNotFound
	}
	return key, nil
}

// Set writes the auth key. The -w flag is last so security reads the password
// from stdin twice; the secret never appears in the argument list.
func (s *Store) Set(secret string) error {
	if secret == "" {
		return errors.New("keychain set: empty secret")
	}
	args := []string{"add-generic-password", "-U", "-a", s.Account, "-s", s.Service}
	for _, path := range s.TrustedPaths {
		if path != "" {
			args = append(args, "-T", path)
		}
	}
	args = append(args, "-w")
	stdin := secret + "\n" + secret + "\n"
	_, stderr, err := s.runner()(s.securityPath(), args, stdin)
	if err != nil {
		return commandError("keychain set", err, stderr)
	}
	return nil
}

// Delete removes the item. Deleting an absent item is not an error.
func (s *Store) Delete() error {
	_, stderr, err := s.runner()(s.securityPath(), []string{
		"delete-generic-password", "-a", s.Account, "-s", s.Service,
	}, "")
	if err != nil {
		if isNotFound(stderr, err) {
			return nil
		}
		return commandError("keychain delete", err, stderr)
	}
	return nil
}

// Exists reports whether an item is stored.
func (s *Store) Exists() (bool, error) {
	_, err := s.Get()
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// Status reports whether an item is stored and, if so, its masked form.
func (s *Store) Status() (present bool, masked string, err error) {
	key, err := s.Get()
	if errors.Is(err, ErrNotFound) {
		return false, "", nil
	}
	if err != nil {
		return false, "", err
	}
	return true, Mask(key), nil
}

// Mask reduces a key to a form safe for logs and JSON: a type prefix plus a
// short identifier, never the secret.
func Mask(key string) string {
	if key == "" {
		return "…"
	}
	parts := strings.Split(key, "-")
	if len(parts) >= 3 && (parts[0] == "hskey" || parts[0] == "tskey") {
		n := 2
		if len(parts) >= 4 {
			n = 3
		}
		return strings.Join(parts[:n], "-") + "…"
	}
	if len(key) <= 4 {
		return "…"
	}
	if len(key) <= 12 {
		return key[:4] + "…"
	}
	return key[:12] + "…"
}

type exitCoder interface {
	ExitCode() int
}

func isNotFound(stderr string, err error) bool {
	if err == nil {
		return false
	}
	var ec exitCoder
	if errors.As(err, &ec) && ec.ExitCode() == 44 {
		return true
	}
	return strings.Contains(strings.ToLower(stderr), "could not be found")
}

func commandError(op string, err error, stderr string) error {
	msg := fmt.Sprintf("%s: %v", op, err)
	if line := lastNonEmptyLine(stderr); line != "" {
		msg += ": " + line
	}
	return errors.New(msg)
}

func lastNonEmptyLine(stderr string) string {
	lines := strings.Split(strings.TrimRight(stderr, "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			if len(line) > 200 {
				line = line[:200] + "…"
			}
			return line
		}
	}
	return ""
}
