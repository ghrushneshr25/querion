package profiles

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestReadDetectsChangedProfilesAndSSOSessions(t *testing.T) {
	dir := t.TempDir()
	credPath := filepath.Join(dir, "credentials")
	cfgPath := filepath.Join(dir, "config")
	t.Setenv("HOME", dir)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", credPath)
	t.Setenv("AWS_CONFIG_FILE", cfgPath)

	writeTestFile(t, credPath, `[default]
aws_access_key_id = OLD
aws_secret_access_key = old

[work]
aws_access_key_id = WORK1
aws_secret_access_key = work1
`)
	writeTestFile(t, cfgPath, `[profile work]
region = us-east-1

[profile sso]
region = us-east-1
sso_session = my-sso

[sso-session my-sso]
sso_start_url = https://example.awsapps.com/start
sso_region = us-east-1
`)
	prev, err := Read()
	if err != nil {
		t.Fatal(err)
	}
	if got := prev.ChangedProfiles(prev); len(got) != 0 {
		t.Fatalf("unchanged snapshot changed profiles: %v", got)
	}

	// Updating one credential section should refresh only that profile.
	writeTestFile(t, credPath, `[default]
aws_access_key_id = OLD
aws_secret_access_key = old

[work]
aws_access_key_id = WORK2
aws_secret_access_key = work2
`)
	cur, err := Read()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cur.ChangedProfiles(prev), []string{"work"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("changed profiles after credentials update = %v, want %v", got, want)
	}
	prev = cur

	// Updating an sso-session refreshes profiles that reference it.
	writeTestFile(t, cfgPath, `[profile work]
region = us-east-1

[profile sso]
region = us-east-1
sso_session = my-sso

[sso-session my-sso]
sso_start_url = https://example.awsapps.com/start
sso_region = ap-south-1
`)
	cur, err = Read()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cur.ChangedProfiles(prev), []string{"sso"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("changed profiles after sso-session update = %v, want %v", got, want)
	}
	prev = cur

	// Refreshing the SSO token cache also refreshes SSO profiles.
	cacheDir := filepath.Join(dir, ".aws", "sso", "cache")
	writeTestFile(t, filepath.Join(cacheDir, "token.json"), `{"accessToken":"v1"}`)
	cur, err = Read()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cur.ChangedProfiles(prev), []string{"sso"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("changed profiles after sso cache update = %v, want %v", got, want)
	}
}

func TestReadMissingFilesIsEmpty(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "missing-credentials"))
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, "missing-config"))
	snap, err := Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Profiles) != 0 {
		t.Fatalf("expected no profiles, got %v", snap.Profiles)
	}
}
