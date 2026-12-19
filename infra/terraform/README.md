# Infrastructure for one cell

One module, `modules/cell`, makes a whole cell in its own AWS account. **Nothing here has been applied to AWS.**

Still to settle before the first real cell:
- **Sign-in.** The private network has no route to the internet, but core must reach the sign-in service. Choose between a private endpoint for Cognito, if Mumbai has one, and a firewall with an allowlist.
- **Public law.** The private connection to the shared corpus account is not written yet.
- **Backups.** Copies to the separate, locked backup account are not written yet.
- **Malware scanning.** GuardDuty for S3 must be confirmed in Mumbai.
- **Versions.** Kubernetes, Aurora, OpenSearch and Valkey versions are examples. Check what Mumbai offers on the day.
- **Organisation rules** that block other regions belong to the organisation, not to a cell.
