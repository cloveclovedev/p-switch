# The project file of Atlas. The image of Dockerfile.migrate holds it, and the
# service migrate of compose.yaml runs: migrate apply --env local
#
# Atlas reads the password from the Compose secret, so the password is never an
# argument or an environment variable. scripts/up.sh writes it in hexadecimal,
# with no newline; urlescape keeps any other password valid in the URL.
locals {
  postgres_password = urlescape(file("/run/secrets/postgres_password"))
}

env "local" {
  url = "postgres://p_switch:${local.postgres_password}@postgres:5432/p_switch?sslmode=disable"
  migration {
    dir = "file://internal/core/database/schema/migrations"
  }
}
