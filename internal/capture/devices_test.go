package capture

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseDump(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "pw-dump.json"))
	if err != nil {
		t.Fatalf("no se puede leer el volcado de prueba: %v", err)
	}
	devices, err := parseDump(data)
	if err != nil {
		t.Fatalf("parseDump: %v", err)
	}
	if len(devices) != 4 {
		t.Fatalf("se esperaban 4 dispositivos, hay %d: %+v", len(devices), devices)
	}
	want := []Device{
		{ID: 35, Class: "Audio/Sink", Name: "alsa_output.pci-0000_00_1f.3.analog-stereo", Description: "Ryzen HD Audio Controller Estéreo analógico", Default: true},
		{ID: 47, Class: "Audio/Source", Name: "alsa_input.pci-0000_00_1f.3.analog-stereo", Description: "Ryzen HD Audio Controller Estéreo analógico"},
		{ID: 98, Class: "Audio/Source", Name: "alsa_input.usb-Generic_Webcam_00000000-02.analog-stereo", Description: "HD Pro Webcam C920 Estéreo analógico", Default: true},
		{ID: 110, Class: "Audio/Sink", Name: "alsa_output.pci-0000_00_01.1.hdmi-stereo", Description: "Radeon High Definition Audio Controller Estéreo digital (HDMI)"},
	}
	for i, w := range want {
		if devices[i] != w {
			t.Errorf("dispositivo %d: got %+v, want %+v", i, devices[i], w)
		}
	}
}

func TestParseDumpInvalid(t *testing.T) {
	if _, err := parseDump([]byte("no es json")); err == nil {
		t.Fatal("se esperaba error con un volcado inválido")
	}
}

func TestParseWPCTLNodeName(t *testing.T) {
	out := []byte("id 98, type PipeWire:Interface:Node\n" +
		"  * media.class = \"Audio/Source\"\n" +
		"  * node.name = \"alsa_input.usb-Ejemplo-02.analog-stereo\"\n")
	name, err := parseWPCTLNodeName(out)
	if err != nil {
		t.Fatalf("parseWPCTLNodeName: %v", err)
	}
	if name != "alsa_input.usb-Ejemplo-02.analog-stereo" {
		t.Fatalf("nombre = %q", name)
	}
	if _, err := parseWPCTLNodeName([]byte("id 1, type PipeWire:Interface:Node\n")); err == nil {
		t.Fatal("se esperaba error si falta node.name")
	}
}

func TestCheckMissingPWRecord(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	err := Check(context.Background())
	if err == nil {
		t.Fatal("se esperaba error sin pw-record en el PATH")
	}
	if !strings.Contains(err.Error(), "pw-record") {
		t.Fatalf("el error no dice qué falta: %v", err)
	}
}

// TestDefaultDelDump: el metadato de PipeWire dice cuál es el dispositivo por defecto.
// Es lo que se usa cuando no hay wpctl, como en el contenedor del programa.
func TestDefaultDelDump(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "pw-dump.json"))
	if err != nil {
		t.Fatalf("no se puede leer el volcado de prueba: %v", err)
	}
	fuente, err := defaultDelDump(context.Background(), "default.audio.source", data)
	if err != nil {
		t.Fatalf("defaultDelDump: %v", err)
	}
	if fuente != "alsa_input.usb-Generic_Webcam_00000000-02.analog-stereo" {
		t.Errorf("la fuente por defecto es %q", fuente)
	}
	salida, err := defaultDelDump(context.Background(), "default.audio.sink", data)
	if err != nil {
		t.Fatalf("defaultDelDump: %v", err)
	}
	if salida != "alsa_output.pci-0000_00_1f.3.analog-stereo" {
		t.Errorf("la salida por defecto es %q", salida)
	}
}

// TestDefaultDelDumpSinMetadata: si no hay metadato, se dice que no se sabe.
func TestDefaultDelDumpSinMetadata(t *testing.T) {
	if _, err := defaultDelDump(context.Background(), "default.audio.source", []byte("[]")); err == nil {
		t.Fatal("se esperaba un error")
	}
}
