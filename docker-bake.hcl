group "default" {
  targets = ["cosi"]
}

target "cosi" {
  dockerfile = "Dockerfile"
  tags       = ["ghcr.io/storj/cosi:latest"]
  output     = ["type=docker"]
}
