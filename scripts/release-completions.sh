#!/bin/sh
set -eu

mkdir -p build/completions
go run ./cmd/am completion bash > build/completions/am.bash
go run ./cmd/am completion zsh > build/completions/_am
