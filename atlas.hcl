# The project file of Atlas. The image of Dockerfile.migrate holds it, and
# p-switch migrate, the entry point of that image, runs: migrate apply --env local
#
# Atlas reads the password from the Compose secret, so the password is never an
# argument or an environment variable. chomp removes the trailing newlines, as
# web, worker, and postgres do. scripts/up.sh writes the password in
# hexadecimal. urlescape escapes most other characters, but it turns a space
# into "+", so a password with a space fails.
locals {
  postgres_password = urlescape(chomp(file("/run/secrets/postgres_password")))
}

env "local" {
  url = "postgres://p_switch:${local.postgres_password}@postgres:5432/p_switch?sslmode=disable"
  migration {
    dir = "file://internal/core/database/schema/migrations"
  }
}
