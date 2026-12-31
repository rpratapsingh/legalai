# Every image, built at once: make images.
# standin plays the outside sources in the test cluster and is never deployed.
# The Go programs compile together in one step while the file reader builds
# beside them. GO_JOBS sets how many packages compile at the same time.
variable "GO_JOBS" { default = "2" }

group "default" { targets = ["go", "docproc"] }

target "go" {
  name       = service
  matrix     = { service = ["agents", "core", "corpus", "ingest", "modelgw", "outbound", "research", "search", "standin"] }
  context    = "."
  dockerfile = "infra/docker/go.Dockerfile"
  args       = { SERVICE = service, GO_JOBS = GO_JOBS }
  tags       = ["legalai/${service}:dev"]
}

target "docproc" {
  context    = "."
  dockerfile = "infra/docker/docproc.Dockerfile"
  tags       = ["legalai/docproc:dev"]
}
