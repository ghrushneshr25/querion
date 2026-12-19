# Embedded cloud CA bundles

## aws-rds-global-bundle.pem

- Source: `https://truststore.pki.rds.amazonaws.com/global/global-bundle.pem`
- Retrieved: 2026-12-13 from the local Amazon RDS global bundle installed at
  `~/.querion/certs/aws-rds-global-bundle.pem`; the network fetch was unavailable
  during this change.
- SHA-256: `90a6f1a7978a1b1b096dca6c57511ca48d3b8cf052f8e704baf358f34ea2f21b`
- Contents: the Amazon RDS global CA bundle (114 certificates at retrieval).

`sslrootcert: "aws-rds"` resolves to this file through `go:embed`. Updating the
bundle is a release change: replace the file, update this note, and run the certs
tests. The explicit path form remains available for private CAs and for GCP Cloud
SQL's per-instance server CA.
