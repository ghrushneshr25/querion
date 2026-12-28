package profiles

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupAWSFiles(t *testing.T) (credPath, cfgPath string) {
	t.Helper()
	dir := t.TempDir()
	credPath = filepath.Join(dir, ".aws", "credentials")
	cfgPath = filepath.Join(dir, ".aws", "config")
	t.Setenv("HOME", dir)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", credPath)
	t.Setenv("AWS_CONFIG_FILE", cfgPath)
	return credPath, cfgPath
}

func strPtr(s string) *string { return &s }

func TestManageCreateUpdateDeleteProfile(t *testing.T) {
	credPath, cfgPath := setupAWSFiles(t)

	// Pre-existing unrelated sections/comments must survive.
	writeTestFile(t, credPath, "# keep me\n[other]\naws_access_key_id = OTHERKEY\naws_secret_access_key = othersecret\n")
	writeTestFile(t, cfgPath, "# config comment\n[profile other]\nregion = eu-west-1\n\n[sso-session team]\nsso_start_url = https://example.awsapps.com/start\n")

	created, err := Create(ProfileInput{
		Name:                 "prod",
		AccessKeyID:          strPtr("AKIAPROD"),
		SecretAccessKey:      strPtr("prod-secret"),
		SessionToken:         strPtr("prod-token"),
		Region:               strPtr("us-east-1"),
		Output:               strPtr("json"),
		STSRegionalEndpoints: strPtr("regional"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Name != "prod" || created.AccessKeyID != "AKIAPROD" || !created.HasSecretAccessKey || !created.HasSessionToken || created.Region != "us-east-1" {
		t.Fatalf("created = %+v", created)
	}
	credRaw, _ := os.ReadFile(credPath)
	cfgRaw, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(credRaw), "# keep me") || !strings.Contains(string(credRaw), "[other]") {
		t.Fatalf("credentials lost unrelated content:\n%s", credRaw)
	}
	if !strings.Contains(string(cfgRaw), "sso-session team") || !strings.Contains(string(cfgRaw), "region = eu-west-1") {
		t.Fatalf("config lost unrelated content:\n%s", cfgRaw)
	}
	if !strings.Contains(string(credRaw), "[prod]\naws_access_key_id = AKIAPROD\naws_secret_access_key = prod-secret\naws_session_token = prod-token") {
		t.Fatalf("credentials not updated:\n%s", credRaw)
	}
	if !strings.Contains(string(cfgRaw), "[profile prod]\nregion = us-east-1\noutput = json\nsts_regional_endpoints = regional") {
		t.Fatalf("config not updated:\n%s", cfgRaw)
	}
	if info, err := os.Stat(credPath); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("credentials permissions = %v, %v", info.Mode().Perm(), err)
	}
	if info, err := os.Stat(cfgPath); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("config permissions = %v, %v", info.Mode().Perm(), err)
	}

	// Listing never returns secret values.
	list, err := List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("list = %+v", list)
	}
	for _, p := range list {
		raw := strings.Join([]string{p.Name, p.AccessKeyID, p.Region, p.Output, p.STSRegionalEndpoints}, " ")
		if strings.Contains(raw, "prod-secret") || strings.Contains(raw, "prod-token") || strings.Contains(raw, "othersecret") {
			t.Fatalf("list leaked secret: %+v", p)
		}
	}

	if _, err := Create(ProfileInput{Name: "prod", AccessKeyID: strPtr("X"), SecretAccessKey: strPtr("Y")}); !errors.Is(err, ErrProfileExists) {
		t.Fatalf("duplicate create err = %v", err)
	}
	if _, err := Create(ProfileInput{Name: "missing-secret", AccessKeyID: strPtr("X")}); err == nil {
		t.Fatal("expected validation error for missing secret")
	}

	// Partial update: omitted fields stay intact; explicit values replace.
	updated, err := Update("prod", ProfileInput{
		SecretAccessKey: strPtr("prod-secret-2"),
		Region:          strPtr("ap-south-1"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.AccessKeyID != "AKIAPROD" || updated.Region != "ap-south-1" || updated.Output != "json" || !updated.HasSessionToken {
		t.Fatalf("updated = %+v", updated)
	}
	credRaw, _ = os.ReadFile(credPath)
	if !strings.Contains(string(credRaw), "aws_secret_access_key = prod-secret-2") || !strings.Contains(string(credRaw), "aws_session_token = prod-token") {
		t.Fatalf("credentials after update:\n%s", credRaw)
	}

	// Clear session token and region.
	updated, err = Update("prod", ProfileInput{
		ClearSessionToken: true,
		Region:            strPtr(""),
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.HasSessionToken || updated.Region != "" {
		t.Fatalf("updated clear = %+v", updated)
	}
	credRaw, _ = os.ReadFile(credPath)
	if strings.Contains(string(credRaw), "aws_session_token") {
		t.Fatalf("session token not removed:\n%s", credRaw)
	}

	if _, err := Update("prod", ProfileInput{Name: "renamed"}); err == nil {
		t.Fatal("expected rename to be rejected")
	}
	if _, err := Update("nope", ProfileInput{Region: strPtr("us-east-1")}); !errors.Is(err, ErrProfileNotFound) {
		t.Fatalf("update missing err = %v", err)
	}

	if err := Delete("prod"); err != nil {
		t.Fatal(err)
	}
	credRaw, _ = os.ReadFile(credPath)
	cfgRaw, _ = os.ReadFile(cfgPath)
	if strings.Contains(string(credRaw), "[prod]") || strings.Contains(string(cfgRaw), "[profile prod]") {
		t.Fatalf("delete left profile behind:\ncred=%s\ncfg=%s", credRaw, cfgRaw)
	}
	if !strings.Contains(string(credRaw), "[other]") || !strings.Contains(string(cfgRaw), "[profile other]") {
		t.Fatalf("delete removed unrelated profiles")
	}
	if err := Delete("prod"); !errors.Is(err, ErrProfileNotFound) {
		t.Fatalf("delete missing err = %v", err)
	}
}

func TestManageConfigOnlyProfile(t *testing.T) {
	_, cfgPath := setupAWSFiles(t)
	writeTestFile(t, cfgPath, "[profile sso]\nregion = us-west-2\nsso_session = team\n[sso-session team]\nsso_start_url = https://example.awsapps.com/start\n")
	p, err := Get("sso")
	if err != nil {
		t.Fatal(err)
	}
	if p.AccessKeyID != "" || p.HasSecretAccessKey || p.Region != "us-west-2" {
		t.Fatalf("config-only profile = %+v", p)
	}
	// Updating region keeps unknown SSO keys untouched.
	if _, err := Update("sso", ProfileInput{Region: strPtr("ap-south-1")}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(raw), "sso_session = team") || !strings.Contains(string(raw), "region = ap-south-1") {
		t.Fatalf("config after update:\n%s", raw)
	}
	// Setting only an access key without a secret is rejected.
	if _, err := Update("sso", ProfileInput{AccessKeyID: strPtr("AKIA")}); err == nil {
		t.Fatal("expected paired credential validation error")
	}
	// Setting both creates a credentials section.
	updated, err := Update("sso", ProfileInput{AccessKeyID: strPtr("AKIA"), SecretAccessKey: strPtr("secret")})
	if err != nil {
		t.Fatal(err)
	}
	if updated.AccessKeyID != "AKIA" || !updated.HasSecretAccessKey {
		t.Fatalf("updated sso = %+v", updated)
	}
}

func TestParseAndImportCredentialsINI(t *testing.T) {
	credPath, cfgPath := setupAWSFiles(t)

	pasted := `[578673726487_NonProd-ViewOnlyAccess]
aws_access_key_id=ASIA
aws_secret_access_key=Ujj7vL
aws_session_token=IQoJb3JpZ2
`
	imported, err := ImportCredentials(pasted, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(imported) != 1 {
		t.Fatalf("imported = %+v", imported)
	}
	got := imported[0]
	if got.Name != "578673726487_NonProd-ViewOnlyAccess" || got.AccessKeyID != "ASIA" || !got.HasSecretAccessKey || !got.HasSessionToken {
		t.Fatalf("imported profile = %+v", got)
	}
	credRaw, _ := os.ReadFile(credPath)
	if !strings.Contains(string(credRaw), "[578673726487_NonProd-ViewOnlyAccess]\naws_access_key_id = ASIA\naws_secret_access_key = Ujj7vL\naws_session_token = IQoJb3JpZ2") {
		t.Fatalf("credentials after import:\n%s", credRaw)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		// Import without region/config keys should not create an empty config file.
		if err != nil {
			t.Fatal(err)
		}
	}

	// Re-importing the same section updates credentials in place and drops an
	// omitted session token (for example when switching from temporary keys).
	updated, err := ImportCredentials("[578673726487_NonProd-ViewOnlyAccess]\naws_access_key_id=ASIA2\naws_secret_access_key=NEWSECRET\n", "")
	if err != nil {
		t.Fatal(err)
	}
	if updated[0].AccessKeyID != "ASIA2" || updated[0].HasSessionToken {
		t.Fatalf("updated imported profile = %+v", updated[0])
	}

	// Multiple sections are accepted in one paste.
	multi, err := ImportCredentials(`[one]
aws_access_key_id=AK1
aws_secret_access_key=SK1
region=us-east-1

[two]
aws_access_key_id=AK2
aws_secret_access_key=SK2
`, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(multi) != 2 {
		t.Fatalf("multi imported = %+v", multi)
	}
	cfgRaw, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(cfgRaw), "[profile one]\nregion = us-east-1") {
		t.Fatalf("config after multi import:\n%s", cfgRaw)
	}

	// Headerless paste uses the fallback profile name.
	headerless, err := ImportCredentials("aws_access_key_id=AK3\naws_secret_access_key=SK3\n", "two")
	if err != nil {
		t.Fatal(err)
	}
	if headerless[0].Name != "two" || headerless[0].AccessKeyID != "AK3" {
		t.Fatalf("headerless import = %+v", headerless[0])
	}

	// Mismatched fallback name or missing required keys are rejected.
	if _, err := ImportCredentials("[three]\naws_access_key_id=AK\naws_secret_access_key=SK\n", "two"); err == nil {
		t.Fatal("expected name mismatch error")
	}
	if _, err := ImportCredentials("[bad]\naws_access_key_id=AK\n", ""); err == nil {
		t.Fatal("expected missing secret error")
	}
	if _, err := ImportCredentials("", ""); err == nil {
		t.Fatal("expected empty input error")
	}
}

func TestManageDefaultProfileHeader(t *testing.T) {
	credPath, cfgPath := setupAWSFiles(t)
	if _, err := Create(ProfileInput{Name: "default", AccessKeyID: strPtr("AKIA"), SecretAccessKey: strPtr("secret"), Region: strPtr("us-east-1")}); err != nil {
		t.Fatal(err)
	}
	credRaw, _ := os.ReadFile(credPath)
	cfgRaw, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(credRaw), "[default]") || !strings.Contains(string(cfgRaw), "[default]\nregion = us-east-1") {
		t.Fatalf("default profile files:\ncred=%s\ncfg=%s", credRaw, cfgRaw)
	}
	if err := Delete("default"); err != nil {
		t.Fatal(err)
	}
}
