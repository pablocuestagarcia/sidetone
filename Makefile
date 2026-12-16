# Sidetone: compilación, pruebas y calidad.
# Todo se ejecuta con la biblioteca estándar salvo el linter, fijado como herramienta en go.mod.

GO ?= go
BIN := bin/sidetone
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT)
COVER := coverage.out
# COBERTURA_MINIMA es el porcentaje de cobertura que el proyecto se exige a sí mismo.
COBERTURA_MINIMA ?= 80

PARAKEET_URL ?= http://127.0.0.1:5092
COMPOSE := docker compose -f deploy/compose.yaml
COMPOSE_TEST := docker compose -f deploy/compose.test.yaml
# DOCKER_LLAMADAS es la carpeta donde el contenedor deja la llamada de prueba.
DOCKER_LLAMADAS ?= $(CURDIR)/.docker-llamadas

# UID y GID los usa Docker Compose: el contenedor tiene que correr como el usuario del
# host, si no los ficheros de las llamadas serían del root.
export UID := $(shell id -u)
export GID := $(shell id -g)
GOLANGCI_VERSION := v2.16.0
GOLANGCI := $(shell $(GO) env GOPATH)/bin/golangci-lint

.DEFAULT_GOAL := build
.PHONY: build test lint cover cover-min fuzz ci docker-build up down llamada docker-test test-docker test-integracion e2e comparar parakeet parakeet-stop fmt clean tools

## build: compila el binario estático en bin/sidetone
build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/sidetone

## test: pruebas unitarias con detector de carreras
test:
	$(GO) test -race ./...

## tools: instala el linter en la versión fijada (no entra en go.mod)
tools:
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VERSION)

## lint: formato, go vet y golangci-lint
lint:
	@out="$$(gofmt -l . )"; if [ -n "$$out" ]; then echo "gofmt: faltan estos ficheros por formatear:"; echo "$$out"; exit 1; fi
	$(GO) vet ./...
	@if [ ! -x "$(GOLANGCI)" ]; then echo "falta $(GOLANGCI); instálalo con «make tools»"; exit 1; fi
	$(GOLANGCI) run ./...

## cover: pruebas con informe de cobertura
cover:
	$(GO) test -race -covermode=atomic -coverprofile=$(COVER) ./...
	$(GO) tool cover -func=$(COVER) | tail -1

## cover-min: pruebas con cobertura y comprobación del mínimo
cover-min:
	@$(GO) test -race -covermode=atomic -coverprofile=$(COVER) ./...
	@total=$$($(GO) tool cover -func=$(COVER) | tail -1 | awk '{print $$NF}' | tr -d '%'); \
	LC_ALL=C awk -v t="$$total" -v m="$(COBERTURA_MINIMA)" 'BEGIN { if (t+0 < m+0) { printf "la cobertura es %.1f %% y el mínimo es %d %%\n", t, m; exit 1 } else { printf "la cobertura es %.1f %% (mínimo %d %%)\n", t, m } }'

## fuzz: fuzzing corto del lector de WAV
fuzz:
	$(GO) test -race -run=Nada -fuzz=FuzzReadWAV -fuzztime=$${FUZZTIME:-60s} ./internal/audio

## ci: lo que se ejecuta en cada cambio
ci: lint test cover-min

## parakeet: levanta el servidor de transcripción y espera a que responda
parakeet:
	$(COMPOSE) up -d parakeet
	@for i in $$(seq 1 120); do 		if curl -fsS $(PARAKEET_URL)/health >/dev/null 2>&1; then echo "parakeet listo en $(PARAKEET_URL)"; exit 0; fi; 		sleep 2; 	done; 	echo "parakeet no responde en $(PARAKEET_URL)"; $(COMPOSE) logs --tail 30 parakeet; exit 2

## parakeet-stop: para el servidor de transcripción
parakeet-stop:
	$(COMPOSE) down

## test-integracion: pruebas contra el servidor parakeet real (lo levanta si no está)
test-integracion:
	@curl -fsS $(PARAKEET_URL)/health >/dev/null 2>&1 || $(MAKE) parakeet
	$(GO) test -race -tags integracion ./...

## docker-build: construye la imagen del programa
docker-build:
	$(COMPOSE) build sidetone

## up: levanta el servidor de transcripción y el programa
up:
	$(COMPOSE) up -d --wait

## down: para el servidor y el programa
down:
	$(COMPOSE) down

## llamada: hace una llamada con el programa dentro del contenedor
llamada:
	$(COMPOSE) run --rm sidetone llamada

## docker-test: comprueba que el contenedor funciona de verdad
docker-test:
	@echo "== comprobando el entorno dentro del contenedor"
	$(COMPOSE) run --rm sidetone comprobar
	@echo "== reproduciendo la llamada simulada dentro del contenedor"
	@rm -rf $(DOCKER_LLAMADAS)
	@mkdir -p $(DOCKER_LLAMADAS)
	LLAMADAS=$(DOCKER_LLAMADAS) $(COMPOSE) run --rm -v "$(PWD)/testdata:/testdata:ro" \
		sidetone reproducir --rapido --yo /testdata/audio/llamada-yo.wav --ellos /testdata/audio/llamada-ellos.wav
	@test -f "$$(find $(DOCKER_LLAMADAS) -name transcripcion.md | head -1)" \
		|| (echo "no se ha escrito el Markdown de la llamada"; exit 1)
	@echo "== el contenedor funciona"

## test-docker: pruebas de integración dentro del contenedor
test-docker:
	$(COMPOSE_TEST) run --rm test

## e2e: pruebas de extremo a extremo con PipeWire virtual (tarea 18)
##
## Monta dos salidas de audio virtuales con pw-cli, reproduce la llamada simulada y
## comprueba que la transcripción sale bien atribuida. Si no hay PipeWire en marcha o
## no está el servidor de transcripción, la prueba se salta con un mensaje claro.
e2e:
	$(GO) test -race -tags e2e -timeout 10m -v ./cmd/sidetone/

## comparar: comparativa de motores sobre los audios de prueba (tarea 15)
comparar:
	@echo "pendiente: comparativa de motores (tarea 15)"

## fmt: formatea el código
fmt:
	gofmt -w .

## clean: borra binarios y cobertura
clean:
	rm -rf bin $(COVER) coverage.html
