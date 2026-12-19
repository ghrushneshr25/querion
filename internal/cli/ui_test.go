package cli

import (
	"bytes"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"

	_ "github.com/ghrushneshr25/querion/internal/builtin"
	"github.com/ghrushneshr25/querion/internal/server"
)

func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "querion-cli-home-")
	if err == nil {
		_ = os.Setenv("HOME", home)
	}
	code := m.Run()
	if home != "" {
		_ = os.RemoveAll(home)
	}
	os.Exit(code)
}

func TestUIFlagDefaults(t *testing.T) {
	cmd := NewRoot(&bytes.Buffer{}, &bytes.Buffer{}, bytes.NewReader(nil))
	ui, _, err := cmd.Find([]string{"ui"})
	if err != nil {
		t.Fatal(err)
	}
	if got := ui.Flags().Lookup("host").DefValue; got != "127.0.0.1" {
		t.Fatalf("ui --host default = %q", got)
	}
	if got := ui.Flags().Lookup("port").DefValue; got != "8080" {
		t.Fatalf("ui --port default = %q", got)
	}
	if got := ui.Flags().Lookup("no-open").DefValue; got != "false" {
		t.Fatalf("ui --no-open default = %q", got)
	}

	serve, _, err := cmd.Find([]string{"serve"})
	if err != nil {
		t.Fatal(err)
	}
	if got := serve.Flags().Lookup("ui").DefValue; got != "false" {
		t.Fatalf("serve --ui default = %q", got)
	}
	if got := serve.Flags().Lookup("host").DefValue; got != "127.0.0.1" {
		t.Fatalf("serve --host default = %q", got)
	}
	if got := serve.Flags().Lookup("port").DefValue; got != "7777" {
		t.Fatalf("serve --port default = %q", got)
	}
}

func TestUIFlagsParse(t *testing.T) {
	cmd := NewRoot(&bytes.Buffer{}, &bytes.Buffer{}, bytes.NewReader(nil))
	ui, _, err := cmd.Find([]string{"ui"})
	if err != nil {
		t.Fatal(err)
	}
	if err := ui.ParseFlags([]string{"--host", "0.0.0.0", "--port", "9100", "--no-open"}); err != nil {
		t.Fatal(err)
	}
	if got := ui.Flags().Lookup("host").Value.String(); got != "0.0.0.0" {
		t.Fatalf("ui --host = %q", got)
	}
	if got := ui.Flags().Lookup("port").Value.String(); got != "9100" {
		t.Fatalf("ui --port = %q", got)
	}
	if got := ui.Flags().Lookup("no-open").Value.String(); got != "true" {
		t.Fatalf("ui --no-open = %q", got)
	}

	serve, _, err := cmd.Find([]string{"serve"})
	if err != nil {
		t.Fatal(err)
	}
	if err := serve.ParseFlags([]string{"--ui", "--host", "::1", "--port", "9200"}); err != nil {
		t.Fatal(err)
	}
	if got := serve.Flags().Lookup("ui").Value.String(); got != "true" {
		t.Fatalf("serve --ui = %q", got)
	}
	if got := serve.Flags().Lookup("host").Value.String(); got != "::1" {
		t.Fatalf("serve --host = %q", got)
	}
	if got := serve.Flags().Lookup("port").Value.String(); got != "9200" {
		t.Fatalf("serve --port = %q", got)
	}
}

func TestServeAndUIModeValidation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"stdio with ui", []string{"serve", "--stdio", "--ui"}, "cannot be combined"},
		{"serve without mode", []string{"serve"}, "choose --http or --stdio"},
		{"serve invalid host", []string{"serve", "--ui", "--host", "192.0.2.10", "--port", "0"}, "must bind localhost"},
		{"ui invalid host", []string{"ui", "--host", "192.0.2.10", "--port", "0", "--no-open"}, "must bind localhost"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := runCLI(t, tc.args...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestUIAndServeUIReportPortConflict(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)

	for _, args := range [][]string{
		{"ui", "--host", "127.0.0.1", "--port", port, "--no-open"},
		{"serve", "--ui", "--host", "127.0.0.1", "--port", port},
	} {
		_, err := runCLI(t, args...)
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "address already in use") {
			t.Fatalf("%v error = %v, want port conflict", args, err)
		}
		if !strings.Contains(err.Error(), "127.0.0.1:"+port) {
			t.Fatalf("%v error should include the address: %v", args, err)
		}
	}
}

func TestUIBannerShowsActualHostAndPort(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	d, err := server.New(server.Options{Addr: "127.0.0.1:0", UI: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Stop() }()
	if d.Port() == 0 {
		t.Fatal("actual port was not resolved")
	}
	var stdout, stderr bytes.Buffer
	r := &root{stdout: &stdout, stderr: &stderr}
	loginURL := r.printUIBanner(d)
	port := strconv.Itoa(d.Port())
	if !strings.Contains(stdout.String(), "127.0.0.1:"+port) {
		t.Fatalf("banner did not show actual address: %q", stdout.String())
	}
	want := "http://127.0.0.1:" + port + "/login?token=" + d.UILoginToken()
	if loginURL != want || !strings.Contains(stdout.String(), want) {
		t.Fatalf("login URL = %q, want %q; banner=%q", loginURL, want, stdout.String())
	}
}
