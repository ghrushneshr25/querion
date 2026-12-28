package webui

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWebUIPersonalAWSProfiles(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, ".aws", "credentials"))
	t.Setenv("AWS_CONFIG_FILE", filepath.Join(dir, ".aws", "config"))

	_, ts, _ := personalTestServer(t, "none")
	defer ts.Close()
	client := ts.Client()
	headers := map[string]string{"X-Querion-UI": "1"}

	status, out, _ := jsonRequest(t, client, http.MethodGet, ts.URL+"/api/v1/aws/profiles", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("list status = %d: %v", status, out)
	}
	if profiles, ok := out["profiles"].([]any); !ok || len(profiles) != 0 {
		t.Fatalf("initial profiles = %v", out)
	}

	// Mutations require the dashboard CSRF header.
	if status, _, _ := jsonRequest(t, client, http.MethodPost, ts.URL+"/api/v1/aws/profiles", map[string]any{
		"name": "prod", "access_key_id": "AKIA", "secret_access_key": "secret",
	}, nil); status != http.StatusForbidden {
		t.Fatalf("post without header status = %d", status)
	}

	status, out, _ = jsonRequest(t, client, http.MethodPost, ts.URL+"/api/v1/aws/profiles", map[string]any{
		"name": "prod", "access_key_id": "AKIAPROD", "secret_access_key": "prod-secret",
		"session_token": "prod-token", "region": "us-east-1", "output": "json",
	}, headers)
	if status != http.StatusCreated {
		t.Fatalf("create status = %d: %v", status, out)
	}
	profile := out["profile"].(map[string]any)
	if profile["name"] != "prod" || profile["access_key_id"] != "AKIAPROD" || profile["has_secret_access_key"] != true || profile["has_session_token"] != true {
		t.Fatalf("created profile = %v", profile)
	}
	if _, leaked := profile["secret_access_key"]; leaked {
		t.Fatalf("created response leaked secret: %v", profile)
	}

	credRaw, err := os.ReadFile(filepath.Join(dir, ".aws", "credentials"))
	if err != nil {
		t.Fatal(err)
	}
	cfgRaw, err := os.ReadFile(filepath.Join(dir, ".aws", "config"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(credRaw), "aws_access_key_id = AKIAPROD") || !strings.Contains(string(credRaw), "aws_secret_access_key = prod-secret") {
		t.Fatalf("credentials file = %s", credRaw)
	}
	if !strings.Contains(string(cfgRaw), "[profile prod]") || !strings.Contains(string(cfgRaw), "region = us-east-1") {
		t.Fatalf("config file = %s", cfgRaw)
	}

	// Duplicate create conflicts.
	if status, _, _ := jsonRequest(t, client, http.MethodPost, ts.URL+"/api/v1/aws/profiles", map[string]any{
		"name": "prod", "access_key_id": "A", "secret_access_key": "B",
	}, headers); status != http.StatusConflict {
		t.Fatalf("duplicate create status = %d", status)
	}

	status, out, _ = jsonRequest(t, client, http.MethodPut, ts.URL+"/api/v1/aws/profiles/prod", map[string]any{
		"region": "ap-south-1",
	}, headers)
	if status != http.StatusOK {
		t.Fatalf("update status = %d: %v", status, out)
	}
	profile = out["profile"].(map[string]any)
	if profile["region"] != "ap-south-1" || profile["has_secret_access_key"] != true || profile["has_session_token"] != true {
		t.Fatalf("updated profile = %v", profile)
	}

	status, out, _ = jsonRequest(t, client, http.MethodGet, ts.URL+"/api/v1/aws/profiles", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("list status = %d: %v", status, out)
	}
	list := out["profiles"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["name"] != "prod" {
		t.Fatalf("profiles = %v", out)
	}
	if _, leaked := list[0].(map[string]any)["secret_access_key"]; leaked {
		t.Fatalf("list leaked secret: %v", list)
	}

	// Paste-import accepts an AWS shared-credentials block and upserts by section name.
	status, out, _ = jsonRequest(t, client, http.MethodPost, ts.URL+"/api/v1/aws/profiles/import", map[string]any{
		"credentials_ini": "[578673726487_NonProd-ViewOnlyAccess]\naws_access_key_id=ASIA\naws_secret_access_key=Ujj7vL\naws_session_token=IQoJb3JpZ2\n",
	}, headers)
	if status != http.StatusOK || out["imported"] != float64(1) {
		t.Fatalf("import status = %d: %v", status, out)
	}
	imported := out["profiles"].([]any)[0].(map[string]any)
	if imported["name"] != "578673726487_NonProd-ViewOnlyAccess" || imported["access_key_id"] != "ASIA" || imported["has_session_token"] != true {
		t.Fatalf("imported profile = %v", imported)
	}
	credRaw, err = os.ReadFile(filepath.Join(dir, ".aws", "credentials"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(credRaw), "[578673726487_NonProd-ViewOnlyAccess]") || !strings.Contains(string(credRaw), "aws_session_token = IQoJb3JpZ2") {
		t.Fatalf("credentials after import = %s", credRaw)
	}

	// Raw text body is also accepted.
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/aws/profiles/import", strings.NewReader("[raw]\naws_access_key_id=RAW\naws_secret_access_key=SECRET\n"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Querion-UI", "1")
	req.Header.Set("Content-Type", "text/plain")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("raw import status = %d", resp.StatusCode)
	}

	for _, name := range []string{"prod", "578673726487_NonProd-ViewOnlyAccess", "raw"} {
		if status, out, _ := jsonRequest(t, client, http.MethodDelete, ts.URL+"/api/v1/aws/profiles/"+name, nil, headers); status != http.StatusOK || out["deleted"] != true {
			t.Fatalf("delete %s status = %d: %v", name, status, out)
		}
	}
	if status, _, _ := jsonRequest(t, client, http.MethodDelete, ts.URL+"/api/v1/aws/profiles/prod", nil, headers); status != http.StatusNotFound {
		t.Fatalf("delete missing status = %d", status)
	}
	if status, _, _ := jsonRequest(t, client, http.MethodGet, ts.URL+"/api/v1/aws/profiles/prod", nil, nil); status != http.StatusNotFound {
		t.Fatalf("get missing status = %d", status)
	}
}
