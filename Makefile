# Makefile — обязательные проверки CI локально. Шаги живут в scripts/ci-local.sh.
SHELL := /bin/bash

.PHONY: ci lint secrets gate ci-image

ci: # lint + secrets + gate (как обязательные джобы ci.yml)
	@bash scripts/ci-local.sh ci

lint: # golangci-lint версии из ci.yml
	@bash scripts/ci-local.sh lint

secrets: # gitleaks по всей истории
	@bash scripts/ci-local.sh secrets

gate: # build, vet, race-тесты, docs-check
	@bash scripts/ci-local.sh gate

ci-image: # docker build slim/full + trivy (нужен Docker)
	@bash scripts/ci-local.sh ci-image
