#!/bin/sh
# Print server.json for the MCP Registry (registry.modelcontextprotocol.io) for one release,
# with one MCPB package per platform and its SHA-256 from checksums.txt.
#   scripts/server-json.sh 0.1.0 dist/checksums.txt > server.json
set -eu
version="$1" sums="$2"
url="https://github.com/Meerkatia/fons/releases/download/v$version"
# The registry refuses a description over 100 characters.
description="Read-only SQL over files, Postgres, MySQL, Redshift, Trino, Snowflake and Spark, from one binary."
[ "${#description}" -le 100 ] || { echo "description is ${#description} characters, the registry allows 100" >&2; exit 1; }
pkg() {
  file="fons_${version}_$1.mcpb"
  sha="$(grep " $file\$" "$sums" | cut -d' ' -f1)"
  [ -n "$sha" ] || { echo "no checksum for $file" >&2; exit 1; }
  printf '    {"registryType": "mcpb", "identifier": "%s/%s", "fileSha256": "%s", "transport": {"type": "stdio"}}' "$url" "$file" "$sha"
}
cat <<JSON
{
  "\$schema": "https://static.modelcontextprotocol.io/schemas/2025-12-11/server.schema.json",
  "name": "io.github.Meerkatia/fons",
  "title": "fons",
  "description": "$description",
  "websiteUrl": "https://meerkatia.github.io/projects/fons/",
  "repository": {"url": "https://github.com/Meerkatia/fons", "source": "github"},
  "version": "$version",
  "packages": [
$(pkg darwin_arm64),
$(pkg darwin_amd64),
$(pkg linux_arm64),
$(pkg linux_amd64)
  ]
}
JSON
