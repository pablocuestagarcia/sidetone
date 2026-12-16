package capture

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

// Device es una fuente o una salida de audio de PipeWire.
type Device struct {
	ID          uint32
	Class       string // media.class: "Audio/Source" o "Audio/Sink"
	Name        string // node.name
	Description string // node.description
	Default     bool
}

type dumpObject struct {
	ID   uint32 `json:"id"`
	Type string `json:"type"`
	Info *struct {
		Props map[string]json.RawMessage `json:"props"`
	} `json:"info"`
	Props    map[string]json.RawMessage `json:"props"`
	Metadata []struct {
		Key   string          `json:"key"`
		Value json.RawMessage `json:"value"`
	} `json:"metadata"`
}

// Devices lista las fuentes y las salidas de audio que publica PipeWire, leyendo su
// volcado JSON (pw-dump). Marca como predeterminadas las que señalan los metadatos
// "default" del propio volcado.
func Devices(ctx context.Context) ([]Device, error) {
	out, err := runOutput(ctx, "pw-dump")
	if err != nil {
		return nil, err
	}
	devices, err := parseDump(out)
	if err != nil {
		return nil, err
	}
	return devices, nil
}

// parseDump interpreta la salida de pw-dump. Es una función pura para poder probarla con
// un volcado guardado.
func parseDump(data []byte) ([]Device, error) {
	var objs []dumpObject
	if err := json.Unmarshal(data, &objs); err != nil {
		return nil, fmt.Errorf("capture: leer pw-dump: %w", err)
	}
	type node struct {
		id          uint32
		class       string
		name        string
		description string
	}
	var (
		nodes         []node
		defaultSource string
		defaultSink   string
	)
	for _, o := range objs {
		switch o.Type {
		case "PipeWire:Interface:Node":
			if o.Info == nil {
				continue
			}
			class := jsonString(o.Info.Props["media.class"])
			if class != "Audio/Source" && class != "Audio/Sink" {
				continue
			}
			nodes = append(nodes, node{
				id:          o.ID,
				class:       class,
				name:        jsonString(o.Info.Props["node.name"]),
				description: jsonString(o.Info.Props["node.description"]),
			})
		case "PipeWire:Interface:Metadata":
			if jsonString(o.Props["metadata.name"]) != "default" {
				continue
			}
			for _, m := range o.Metadata {
				switch m.Key {
				case "default.audio.source":
					defaultSource = metadataName(m.Value)
				case "default.audio.sink":
					defaultSink = metadataName(m.Value)
				}
			}
		}
	}
	devices := make([]Device, 0, len(nodes))
	for _, n := range nodes {
		d := Device{
			ID:          n.id,
			Class:       n.class,
			Name:        n.name,
			Description: n.description,
		}
		if n.class == "Audio/Source" {
			d.Default = n.name != "" && n.name == defaultSource
		} else {
			d.Default = n.name != "" && n.name == defaultSink
		}
		devices = append(devices, d)
	}
	sort.Slice(devices, func(i, j int) bool { return devices[i].ID < devices[j].ID })
	return devices, nil
}

func jsonString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return s
}

func metadataName(raw json.RawMessage) string {
	var obj struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil && obj.Name != "" {
		return obj.Name
	}
	return jsonString(raw)
}

// DefaultSource devuelve el node.name de la fuente de audio predeterminada.
func DefaultSource(ctx context.Context) (string, error) {
	return defaultDispositivo(ctx, "@DEFAULT_AUDIO_SOURCE@", "default.audio.source", "la fuente")
}

// DefaultSink devuelve el node.name de la salida de audio predeterminada.
func DefaultSink(ctx context.Context) (string, error) {
	return defaultDispositivo(ctx, "@DEFAULT_AUDIO_SINK@", "default.audio.sink", "la salida")
}

// defaultDispositivo devuelve el nombre del dispositivo por defecto.
//
// Se pregunta primero a wpctl, que es quien sabe cuál está puesta. Si wpctl no está
// —el contenedor del programa solo lleva pipewire-bin, no wireplumber— se usa el
// metadato que el propio PipeWire publica sobre sus dispositivos por defecto: dice lo
// mismo.
func defaultDispositivo(ctx context.Context, objetivo, clave, que string) (string, error) {
	out, err := runOutput(ctx, "wpctl", "inspect", objetivo)
	if err == nil {
		if name, perr := parseWPCTLNodeName(out); perr == nil {
			return name, nil
		}
	}
	dump, derr := runOutput(ctx, "pw-dump")
	if derr == nil {
		nombre, err := defaultDelDump(ctx, clave, dump)
		if err == nil {
			return nombre, nil
		}
		derr = err
	}
	if err != nil {
		return "", fmt.Errorf("capture: resolver %s por defecto: %w", que, err)
	}
	return "", fmt.Errorf("capture: resolver %s por defecto: %w", que, derr)
}

// defaultDelDump devuelve el nombre del dispositivo por defecto que publica el
// metadato de PipeWire.
func defaultDelDump(ctx context.Context, clave string, out []byte) (string, error) {
	var objs []dumpObject
	if err := json.Unmarshal(out, &objs); err != nil {
		return "", fmt.Errorf("capture: leer pw-dump: %w", err)
	}
	for _, o := range objs {
		if o.Type != "PipeWire:Interface:Metadata" {
			continue
		}
		if jsonString(o.Props["metadata.name"]) != "default" {
			continue
		}
		for _, m := range o.Metadata {
			if m.Key != clave {
				continue
			}
			if nombre := metadataName(m.Value); nombre != "" {
				return nombre, nil
			}
		}
	}
	return "", errors.New("PipeWire no dice cuál es el dispositivo por defecto")
}

func parseWPCTLNodeName(out []byte) (string, error) {
	for _, raw := range strings.Split(string(out), "\n") {
		line := strings.TrimSpace(raw)
		line = strings.TrimSpace(strings.TrimPrefix(line, "*"))
		key, value, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) != "node.name" {
			continue
		}
		value = strings.TrimSpace(value)
		if unquoted, err := strconv.Unquote(value); err == nil {
			value = unquoted
		}
		if value == "" {
			return "", errors.New("node.name está vacío")
		}
		return value, nil
	}
	return "", errors.New("la salida de wpctl no incluye node.name")
}

// Check comprueba que pw-record esté instalado y que PipeWire responda. El error dice qué
// falta.
func Check(ctx context.Context) error {
	if _, err := exec.LookPath("pw-record"); err != nil {
		return fmt.Errorf("capture: no se encuentra pw-record (instala PipeWire): %w", err)
	}
	if _, err := exec.LookPath("pw-dump"); err != nil {
		return fmt.Errorf("capture: no se encuentra pw-dump (instala PipeWire): %w", err)
	}
	out, err := runOutput(ctx, "pw-dump")
	if err != nil {
		return fmt.Errorf("capture: PipeWire no responde: %w", err)
	}
	if _, err := parseDump(out); err != nil {
		return fmt.Errorf("capture: PipeWire respondió con datos inesperados: %w", err)
	}
	return nil
}

func runOutput(ctx context.Context, name string, args ...string) ([]byte, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return nil, fmt.Errorf("capture: no se encuentra %s: %w", name, err)
	}
	cmd := exec.CommandContext(ctx, path, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("capture: %s: %w", name, ctxErr)
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("capture: %s falló: %w: %s", name, err, msg)
		}
		return nil, fmt.Errorf("capture: %s falló: %w", name, err)
	}
	return stdout.Bytes(), nil
}
