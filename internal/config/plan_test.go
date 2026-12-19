package config

import "testing"

func TestSecretsManagerAuthSpecRegionFallback(t *testing.T) {
	cases := []struct {
		name string
		p    Profile
		want string
	}{
		{
			name: "aws.region",
			p:    Profile{Credentials: Credentials{Provider: "aws_secrets_manager", SecretID: "secret"}, AWS: &AWSConfig{Region: "eu-west-1"}},
			want: "eu-west-1",
		},
		{
			name: "arn region",
			p:    Profile{Credentials: Credentials{Provider: "aws_secrets_manager", SecretID: "arn:aws:secretsmanager:ap-southeast-2:123456789012:secret:name"}},
			want: "ap-southeast-2",
		},
		{
			name: "credentials.region wins",
			p: Profile{
				Credentials: Credentials{Provider: "aws_secrets_manager", SecretID: "arn:aws:secretsmanager:ap-southeast-2:123456789012:secret:name", Region: "us-east-1"},
				AWS:         &AWSConfig{Region: "eu-west-1"},
			},
			want: "us-east-1",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := tc.p.AuthSpec()
			if got, _ := spec.Options["region"].(string); got != tc.want {
				t.Fatalf("region option = %q, want %q", got, tc.want)
			}
		})
	}
}
