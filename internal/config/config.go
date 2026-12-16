// Package config carga la configuración del programa: fichero YAML, variables de entorno
// y opciones de la línea de órdenes.
//
// La precedencia es: opción de la línea de órdenes > variable de entorno > fichero de
// configuración > valor por defecto.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/pablocuestagarcia/sidetone/internal/vad"
)

// Valores por defecto.
const (
	// SalidaPorDefecto es la carpeta donde se guardan las llamadas.
	SalidaPorDefecto = "~/Llamadas"
	// MotorPorDefecto es el motor con el que se transcribe si no se indica otro.
	MotorPorDefecto = "parakeet"
	// IdiomaPorDefecto es el idioma del audio si no se indica otro.
	IdiomaPorDefecto = "es"
	// FrecuenciaPorDefecto es la frecuencia de muestreo. El programa solo trabaja a
	// 16 kHz.
	FrecuenciaPorDefecto = 16000
)

// Variables de entorno que se leen.
const (
	envSalida      = "SIDETONE_SALIDA"
	envIdioma      = "SIDETONE_IDIOMA"
	envMotor       = "SIDETONE_MOTOR"
	envYo          = "SIDETONE_YO"
	envEllos       = "SIDETONE_ELLOS"
	envPausaMS     = "SIDETONE_SEGMENTADOR_PAUSA_MS"
	envPrevioMS    = "SIDETONE_SEGMENTADOR_PREVIO_MS"
	envMinimoMS    = "SIDETONE_SEGMENTADOR_MINIMO_MS"
	envMaximoS     = "SIDETONE_SEGMENTADOR_MAXIMO_S"
	envParakeetURL = "SIDETONE_PARAKEET_URL"
)

// Config es la configuración del programa.
type Config struct {
	// Salida es la carpeta donde se guardan las llamadas.
	Salida string `yaml:"salida"`
	// Idioma es el idioma del audio: "es" o "en".
	Idioma string `yaml:"idioma"`
	// Motor es el nombre del motor con el que se transcribe.
	Motor string `yaml:"motor"`
	// Audio son los dispositivos de captura.
	Audio Audio `yaml:"audio"`
	// Segmentador son los parámetros del segmentador de voz.
	Segmentador Segmentador `yaml:"segmentador"`
	// Motores es la configuración de cada motor.
	Motores map[string]map[string]any `yaml:"motores"`
	// Diarizacion es la configuración de la diarización al colgar.
	Diarizacion Diarizacion `yaml:"diarizacion"`
	// Terminal es la configuración de la salida por terminal.
	Terminal Terminal `yaml:"terminal"`
}

// Audio son los dispositivos de captura.
type Audio struct {
	// Yo es la fuente del micrófono: "default" o el node.name de una fuente.
	Yo string `yaml:"yo"`
	// Ellos es la salida de la que se captura el monitor: "default" o el node.name.
	Ellos string `yaml:"ellos"`
	// Frecuencia es la frecuencia de muestreo. Solo se admite 16000.
	Frecuencia int `yaml:"frecuencia"`
}

// Segmentador son los parámetros del segmentador de voz.
type Segmentador struct {
	// PausaMS es el silencio que cierra una frase.
	PausaMS int `yaml:"pausa_ms"`
	// PrevioMS es el audio anterior al inicio de la voz que se conserva.
	PrevioMS int `yaml:"previo_ms"`
	// MinimoMS es la voz más corta que se entrega.
	MinimoMS int `yaml:"minimo_ms"`
	// MaximoS es el corte forzado de una frase.
	MaximoS int `yaml:"maximo_s"`
}

// Diarizacion es la configuración de la diarización al colgar.
type Diarizacion struct {
	// Activa indica si se diariza al terminar la llamada.
	Activa bool `yaml:"activa"`
	// Motor es el motor que diariza.
	Motor string `yaml:"motor"`
}

// Terminal es la configuración de la salida por terminal.
type Terminal struct {
	// Color es "auto", "yes" o "no".
	Color string `yaml:"color"`
}

// Opciones son los valores que se pueden dar en la línea de órdenes. Los vacíos no mandan
// sobre lo demás.
type Opciones struct {
	// Salida es la carpeta donde se guardan las llamadas.
	Salida string
	// Idioma es el idioma del audio.
	Idioma string
	// Motor es el motor con el que se transcribe.
	Motor string
	// Yo y Ellos son los dispositivos de captura.
	Yo, Ellos string
	// Segmentador sustituye a los valores del segmentador.
	Segmentador *Segmentador
	// Fichero es la ruta del fichero de configuración. Si está vacía se usa el del
	// usuario.
	Fichero string
}

// porDefecto devuelve la configuración con los valores por defecto.
func porDefecto() Config {
	return Config{
		Salida: SalidaPorDefecto,
		Idioma: IdiomaPorDefecto,
		Motor:  MotorPorDefecto,
		Audio: Audio{
			Yo:         "default",
			Ellos:      "default",
			Frecuencia: FrecuenciaPorDefecto,
		},
		Segmentador: Segmentador{
			PausaMS:  int(vad.DefaultPausa / time.Millisecond),
			PrevioMS: int(vad.DefaultPrevio / time.Millisecond),
			MinimoMS: int(vad.DefaultMinimo / time.Millisecond),
			MaximoS:  int(vad.DefaultMaximo / time.Second),
		},
		Motores: map[string]map[string]any{
			"parakeet": {"url": "http://127.0.0.1:5092"},
		},
		// La diarización todavía no está implementada (es la tarea 13), así que va
		// desactivada por defecto: si alguien la activa, el programa avisa de que no
		// hace nada en vez de dar la impresión de que sí.
		Diarizacion: Diarizacion{Activa: false, Motor: "parakeet"},
		Terminal:    Terminal{Color: "auto"},
	}
}

// Cargar lee el fichero de configuración, aplica las variables de entorno y las opciones
// de la línea de órdenes, y devuelve la configuración final ya validada.
func Cargar(o Opciones) (Config, error) {
	cfg := porDefecto()

	ruta := o.Fichero
	explicito := ruta != ""
	if !explicito {
		ruta = RutaPorDefecto()
	}
	if err := cfg.leerFichero(ruta, explicito); err != nil {
		return Config{}, err
	}
	if err := cfg.leerEntorno(); err != nil {
		return Config{}, err
	}
	cfg.aplicarOpciones(o)
	if err := cfg.validar(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// RutaPorDefecto devuelve la ruta del fichero de configuración del usuario.
func RutaPorDefecto() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".config", "sidetone", "config.yaml")
	}
	return filepath.Join(home, ".config", "sidetone", "config.yaml")
}

// leerFichero lee el fichero de configuración. Si no existe y no se pidió de forma
// explícita, no es un error: se quedan los valores por defecto.
func (c *Config) leerFichero(ruta string, explicito bool) error {
	datos, err := os.ReadFile(ruta)
	if err != nil {
		if os.IsNotExist(err) && !explicito {
			return nil
		}
		return fmt.Errorf("config: no se puede leer el fichero de configuración %s: %w", ruta, err)
	}
	if err := yaml.Unmarshal(datos, c); err != nil {
		return fmt.Errorf("config: el fichero de configuración %s no se puede leer: %w", ruta, err)
	}
	return nil
}

// leerEntorno aplica las variables de entorno.
func (c *Config) leerEntorno() error {
	if v := os.Getenv(envSalida); v != "" {
		c.Salida = v
	}
	if v := os.Getenv(envIdioma); v != "" {
		c.Idioma = v
	}
	if v := os.Getenv(envMotor); v != "" {
		c.Motor = v
	}
	if v := os.Getenv(envYo); v != "" {
		c.Audio.Yo = v
	}
	if v := os.Getenv(envEllos); v != "" {
		c.Audio.Ellos = v
	}

	for _, e := range []struct {
		env   string
		valor *int
	}{
		{envPausaMS, &c.Segmentador.PausaMS},
		{envPrevioMS, &c.Segmentador.PrevioMS},
		{envMinimoMS, &c.Segmentador.MinimoMS},
		{envMaximoS, &c.Segmentador.MaximoS},
	} {
		v := os.Getenv(e.env)
		if v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("config: la variable %s debe ser un número entero, no %q", e.env, v)
		}
		*e.valor = n
	}

	if v := os.Getenv(envParakeetURL); v != "" {
		if c.Motores == nil {
			c.Motores = map[string]map[string]any{}
		}
		if c.Motores["parakeet"] == nil {
			c.Motores["parakeet"] = map[string]any{}
		}
		c.Motores["parakeet"]["url"] = v
	}
	return nil
}

// aplicarOpciones aplica las opciones de la línea de órdenes, que mandan sobre todo lo
// demás.
func (c *Config) aplicarOpciones(o Opciones) {
	if o.Salida != "" {
		c.Salida = o.Salida
	}
	if o.Idioma != "" {
		c.Idioma = o.Idioma
	}
	if o.Motor != "" {
		c.Motor = o.Motor
	}
	if o.Yo != "" {
		c.Audio.Yo = o.Yo
	}
	if o.Ellos != "" {
		c.Audio.Ellos = o.Ellos
	}
	if o.Segmentador != nil {
		c.Segmentador = *o.Segmentador
	}
}

// validar comprueba que la configuración tiene sentido. Los mensajes dicen qué clave falla y
// qué valores admite.
func (c *Config) validar() error {
	if c.Idioma != "es" && c.Idioma != "en" {
		return fmt.Errorf("config: la clave idioma debe ser «es» o «en», no %q", c.Idioma)
	}
	if c.Motor == "" {
		return errors.New("config: la clave motor no puede estar vacía")
	}
	if c.Audio.Frecuencia != 0 && c.Audio.Frecuencia != FrecuenciaPorDefecto {
		return fmt.Errorf("config: la clave audio.frecuencia solo admite %d, no %d", FrecuenciaPorDefecto, c.Audio.Frecuencia)
	}
	for _, k := range []struct {
		clave string
		valor int
	}{
		{"segmentador.pausa_ms", c.Segmentador.PausaMS},
		{"segmentador.previo_ms", c.Segmentador.PrevioMS},
		{"segmentador.minimo_ms", c.Segmentador.MinimoMS},
		{"segmentador.maximo_s", c.Segmentador.MaximoS},
	} {
		if k.valor <= 0 {
			return fmt.Errorf("config: la clave %s debe ser un número positivo, no %d", k.clave, k.valor)
		}
	}
	switch c.Terminal.Color {
	case "auto", "yes", "no":
	default:
		return fmt.Errorf("config: la clave terminal.color debe ser «auto», «yes» o «no», no %q", c.Terminal.Color)
	}
	return nil
}

// VAD devuelve los parámetros del segmentador de voz.
func (c Config) VAD() vad.Config {
	cfg := vad.DefaultConfig()
	cfg.Pausa = time.Duration(c.Segmentador.PausaMS) * time.Millisecond
	cfg.Previo = time.Duration(c.Segmentador.PrevioMS) * time.Millisecond
	cfg.Minimo = time.Duration(c.Segmentador.MinimoMS) * time.Millisecond
	cfg.Maximo = time.Duration(c.Segmentador.MaximoS) * time.Second
	return cfg
}

// MotorCfg devuelve la configuración del motor indicado, con los parámetros del
// segmentador ya puestos.
func (c Config) MotorCfg(nombre string) map[string]any {
	bloque := map[string]any{}
	for k, v := range c.Motores[nombre] {
		bloque[k] = v
	}
	bloque["segmentador"] = map[string]any{
		"pausa_ms":  c.Segmentador.PausaMS,
		"previo_ms": c.Segmentador.PrevioMS,
		"minimo_ms": c.Segmentador.MinimoMS,
		"maximo_s":  c.Segmentador.MaximoS,
	}
	return bloque
}

// RutaSalida devuelve la carpeta donde se guardan las llamadas, con la «~» desplegada.
func (c Config) RutaSalida() (string, error) {
	return expandir(c.Salida)
}

// expandir sustituye la «~» inicial por la carpeta del usuario.
func expandir(ruta string) (string, error) {
	if !strings.HasPrefix(ruta, "~") {
		return ruta, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("config: no se puede saber la carpeta del usuario: %w", err)
	}
	if ruta == "~" {
		return home, nil
	}
	return filepath.Join(home, strings.TrimPrefix(ruta, "~")), nil
}
