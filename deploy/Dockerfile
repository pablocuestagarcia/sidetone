# Imagen de sidetone: se compila con Go y se ejecuta sobre Ubuntu con las
# herramientas de PipeWire (pw-record), que es lo que hace falta para capturar.
#
# El usuario no es fijo: lo da Docker Compose, para que los ficheros de las llamadas
# salgan con el UID del usuario del host.

# --- Compilación ---
FROM golang:1.27-bookworm AS build

WORKDIR /src

# Primero solo los módulos: así la capa de dependencias se cachea y no se vuelve a
# descargar en cada cambio de código.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=dev
ARG COMMIT=none
RUN CGO_ENABLED=0 go build -trimpath \
	-ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
	-o /out/sidetone ./cmd/sidetone

# --- Ejecución ---
#
# Se usa Ubuntu y no Debian a propósito: las herramientas de PipeWire de Debian son
# más antiguas y su «pw-dump» devuelve un JSON que no se puede leer, así que el programa
# no vería los dispositivos. Con la misma versión que el host, todo habla el mismo
# idioma.
FROM ubuntu:26.04

# pipewire-bin trae pw-record (que es como se captura el audio), pw-dump y wpctl;
# ca-certificates y tzdata hacen falta para las conexiones y para las horas de la
# llamada.
RUN apt-get update \
	&& apt-get install -y --no-install-recommends pipewire-bin ca-certificates tzdata \
	&& rm -rf /var/lib/apt/lists/*

COPY --from=build /out/sidetone /usr/local/bin/sidetone

# El socket de PipeWire vive en la carpeta de ejecución del usuario.
ENV XDG_RUNTIME_DIR=/run/user/1000

ENTRYPOINT ["/usr/local/bin/sidetone"]
CMD ["help"]
