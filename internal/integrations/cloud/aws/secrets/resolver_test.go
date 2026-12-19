package secrets

import (
	"context"
	"testing"

	"github.com/ghrushneshr25/querion/internal/config"

	_ "github.com/ghrushneshr25/querion/internal/integrations/cloud/aws/secretsmanager"
	_ "github.com/ghrushneshr25/querion/internal/integrations/database/auth/password"
)

type fakeSM struct {
	profile, region, secret, stage string
}

func (f *fakeSM) GetSecretString(ctx context.Context, profile, region, secretID, versionStage string) (string, error) {
	f.profile, f.region, f.secret, f.stage = profile, region, secretID, versionStage
	return `{"username":"dbuser","password":"dbpass"}`, nil
}

func TestResolveInlineEnv(t *testing.T) {
	t.Setenv("TEST_PG_PW", "fromenv")
	p := &config.Profile{
		Name:       "local",
		Connection: config.Connection{User: "u"},
		Credentials: config.Credentials{
			Provider: "inline",
			Password: "${TEST_PG_PW}",
		},
	}
	r := NewResolver(nil)
	out, err := r.Resolve(context.Background(), p)
	if err != nil || out.Password != "fromenv" {
		t.Fatalf("got %+v err %v", out, err)
	}
}

func TestSecretsManagerProfiles(t *testing.T) {
	f := &fakeSM{}
	r := NewResolver(f)
	p := &config.Profile{
		Name:       "stg",
		Connection: config.Connection{User: "connuser"},
		Credentials: config.Credentials{
			Provider:     "aws_secrets_manager",
			SecretID:     "my/secret",
			Profile:      "secrets-profile",
			Region:       "us-east-1",
			VersionStage: "AWSCURRENT",
		},
		AWS: &config.AWSConfig{Profile: "ssm-profile", Region: "ap-south-1"},
	}
	out, err := r.Resolve(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if out.User != "dbuser" || out.Password != "dbpass" {
		t.Fatalf("got %+v", out)
	}
	if f.profile != "secrets-profile" || f.region != "us-east-1" {
		t.Fatalf("aws call profile=%q region=%q", f.profile, f.region)
	}
	if f.secret != "my/secret" || f.stage != "AWSCURRENT" {
		t.Fatalf("aws call secret=%q stage=%q", f.secret, f.stage)
	}
}
