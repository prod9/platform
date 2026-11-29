#!/bin/sh
# Prints the ENTRYPOINT and CMD recorded in an exported image's config, one per line, so
# smoke can hold the start contract (docs/spec/frameworks.md, "Every runner starts under
# tini") without running the image.
set -o errexit

tar -xOf "$1" | grep -aoE '"(Entrypoint|Cmd)":\[[^]]*\]' | sort -u
