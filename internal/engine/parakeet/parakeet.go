package parakeet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
	"github.com/pablocuestagarcia/sidetone/internal/engine"
	"github.com/pablocuestagarcia/sidetone/internal/vad"
)

const (
	// DefaultEspera es el tiempo de espera de cada petición de transcripción.
	DefaultEspera = 30 * time.Second
	// CheckEspera es el tiempo de espera de la comprobación de salud del servidor.
	CheckEspera = 5 * time.Second
	// MaxPending es el audio que puede acumular una sesión sin resolver (en cola más en
	// envío) antes de descartar las frases más antiguas.
	MaxPending = 60 * time.Second
	// esperaReintento es la pausa antes de reintentar una petición fallida.
	esperaReintento = 200 * time.Millisecond
	// maxRespuesta limita lo que se lee de una respuesta del servidor.
	maxRespuesta = 4 << 20
	// apiKeyVar es la variable de entorno de la que se lee la clave de API. Nunca se lee
	// del fichero de configuración, para que no acabe en un fichero de texto.
	apiKeyVar = "PARAKEET_API_KEY"
)

func init() {
	engine.Register("parakeet", New)
}

// Engine es el motor por frases que envía cada frase al servidor achetronic/parakeet por
// HTTP. Una instancia sirve para toda la llamada: de ella se abre una sesión por canal.
type Engine struct {
	baseURL string
	espera  time.Duration
	apiKey  string
	segCfg  vad.Config
	client  *http.Client
}

var _ engine.Engine = (*Engine)(nil)

// New construye el motor a partir de su bloque de configuración:
//
//	url: http://127.0.0.1:5092   # obligatorio
//	espera: 30s                  # tiempo de espera por petición
//	segmentador:                 # opcional; lo inyecta la configuración del programa
//	  pausa_ms: 600
//	  previo_ms: 200
//	  minimo_ms: 250
//	  maximo_s: 20
//
// La clave de API, si el servidor la pide, se lee de la variable de entorno
// PARAKEET_API_KEY.
func New(cfg map[string]any) (engine.Engine, error) {
	e := &Engine{
		espera: DefaultEspera,
		segCfg: vad.DefaultConfig(),
		client: &http.Client{},
	}
	v, ok := cfg["url"]
	if !ok {
		return nil, errors.New("parakeet: falta la clave url (por ejemplo, http://127.0.0.1:5092)")
	}
	s, ok := v.(string)
	if !ok {
		return nil, fmt.Errorf("parakeet: la clave url debe ser un texto, no %T", v)
	}
	e.baseURL = strings.TrimRight(strings.TrimSpace(s), "/")
	if u, err := url.Parse(e.baseURL); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("parakeet: la url %q no es una dirección http o https válida", s)
	}
	if v, ok := cfg["espera"]; ok {
		d, err := duracion("espera", v)
		if err != nil {
			return nil, err
		}
		e.espera = d
	}
	if v, ok := cfg["segmentador"]; ok {
		c, err := segmentador(v)
		if err != nil {
			return nil, err
		}
		e.segCfg = c
	}
	e.apiKey = os.Getenv(apiKeyVar)
	return e, nil
}

// Name devuelve el nombre con el que está registrado el motor.
func (e *Engine) Name() string { return "parakeet" }

// Capabilities: el motor transcribe frases ya cerradas, así que no da parciales. La
// diarización es una interfaz aparte (internal/diarize) y no se usa en esta versión.
func (e *Engine) Capabilities() engine.Capabilities {
	return engine.Capabilities{Streaming: false, Diarization: false}
}

// Check comprueba que el servidor responde y está listo para transcribir.
func (e *Engine) Check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, CheckEspera)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.baseURL+"/health", nil)
	if err != nil {
		return fmt.Errorf("parakeet: preparar la comprobación de salud: %w", err)
	}
	e.autorizar(req)
	resp, err := e.client.Do(req)
	if err != nil {
		return fmt.Errorf("parakeet: el servidor %s no responde: %w", e.baseURL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("parakeet: el servidor %s devuelve %s en /health", e.baseURL, resp.Status)
	}
	var salud struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(body, &salud); err != nil || salud.Status != "ok" {
		return fmt.Errorf("parakeet: el servidor %s no está listo (status: %q)", e.baseURL, salud.Status)
	}
	return nil
}

// Open abre una sesión para un canal. El idioma es obligatorio: si no se envía, el
// servidor transcribe en inglés.
func (e *Engine) Open(ctx context.Context, o engine.SessionOptions) (engine.Session, error) {
	if !o.Channel.Valid() {
		return nil, fmt.Errorf("parakeet: canal desconocido %q", o.Channel)
	}
	if o.Language == "" {
		return nil, errors.New("parakeet: falta el idioma de la sesión; el servidor transcribiría en inglés")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return newSession(e, ctx, o, MaxPending), nil
}

// autorizar añade la cabecera de autenticación si hay una clave configurada.
func (e *Engine) autorizar(req *http.Request) {
	if e.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+e.apiKey)
	}
}

// respuesta es lo que se lee de una respuesta verbose_json del servidor.
type respuesta struct {
	Text     string     `json:"text"`
	Segments []segmento `json:"segments"`
}

// segmento es un tramo con horas de la respuesta. Start y End son segundos relativos al
// audio de la frase enviada.
type segmento struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Text  string  `json:"text"`
}

// peticion envía una frase al servidor y devuelve su respuesta. El tiempo de espera es el
// del motor; el contexto de la sesión, si se cancela, corta la petición.
func (e *Engine) peticion(ctx context.Context, f frase, idioma string) (respuesta, error) {
	ctx, cancel := context.WithTimeout(ctx, e.espera)
	defer cancel()

	body, contentType, err := formulario(f.id, f.pcm, idioma)
	if err != nil {
		return respuesta{}, fmt.Errorf("parakeet: preparar la petición: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.baseURL+"/v1/audio/transcriptions", bytes.NewReader(body))
	if err != nil {
		return respuesta{}, fmt.Errorf("parakeet: preparar la petición: %w", err)
	}
	req.Header.Set("Content-Type", contentType)
	e.autorizar(req)

	resp, err := e.client.Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return respuesta{}, fmt.Errorf("parakeet: tiempo de espera agotado (%s)", e.espera)
		}
		return respuesta{}, fmt.Errorf("parakeet: no se pudo conectar con %s: %w", e.baseURL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxRespuesta))
	if err != nil {
		return respuesta{}, fmt.Errorf("parakeet: leer la respuesta: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return respuesta{}, nuevoErrorHTTP(resp.StatusCode, data)
	}
	var r respuesta
	if err := json.Unmarshal(data, &r); err != nil {
		return respuesta{}, fmt.Errorf("parakeet: respuesta ilegible: %w", err)
	}
	return r, nil
}

// formulario construye el cuerpo multipart de una petición: el WAV de la frase y los
// campos que pide el servidor. El nombre del fichero acaba en .wav porque el servidor
// deduce el formato de la extensión.
func formulario(id string, pcm []int16, idioma string) ([]byte, string, error) {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	parte, err := w.CreateFormFile("file", id+".wav")
	if err == nil {
		_, err = parte.Write(audio.EncodeWAV(pcm))
	}
	if err == nil {
		err = w.WriteField("language", idioma)
	}
	if err == nil {
		err = w.WriteField("response_format", "verbose_json")
	}
	if err == nil {
		err = w.Close()
	}
	if err != nil {
		return nil, "", err
	}
	return b.Bytes(), w.FormDataContentType(), nil
}

// errorHTTP es un error que el servidor devuelve con un código de estado.
type errorHTTP struct {
	codigo  int
	mensaje string
}

func (e *errorHTTP) Error() string {
	if e.mensaje != "" {
		return fmt.Sprintf("parakeet: %d: %s", e.codigo, e.mensaje)
	}
	return fmt.Sprintf("parakeet: %d", e.codigo)
}

// reintentable indica si vale la pena reintentar la petición: un servidor ocupado o caído
// puede recuperarse; una petición mal formada, no.
func (e *errorHTTP) reintentable() bool {
	return e.codigo == http.StatusTooManyRequests || e.codigo >= 500
}

// nuevoErrorHTTP convierte una respuesta de error del servidor en un error, con el
// mensaje que manda en el cuerpo si lo trae.
func nuevoErrorHTTP(codigo int, body []byte) error {
	var r struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	e := &errorHTTP{codigo: codigo}
	if json.Unmarshal(body, &r) == nil {
		e.mensaje = strings.TrimSpace(r.Error.Message)
	}
	return e
}

// reintentable indica si un error de petición merece un reintento. Los errores de
// transporte y las esperas agotadas se reintentan; los del servidor, solo si lo dice el
// propio error.
func reintentable(err error) bool {
	var he *errorHTTP
	if errors.As(err, &he) {
		return he.reintentable()
	}
	return true
}

// duracion lee un valor de configuración como duración: un texto como "30s" o un número
// entero de segundos.
func duracion(clave string, v any) (time.Duration, error) {
	var d time.Duration
	switch x := v.(type) {
	case string:
		p, err := time.ParseDuration(x)
		if err != nil {
			return 0, fmt.Errorf("parakeet: la clave %s debe ser una duración (por ejemplo, 30s), no %q", clave, x)
		}
		d = p
	case time.Duration:
		d = x
	case int:
		d = time.Duration(x) * time.Second
	case int64:
		d = time.Duration(x) * time.Second
	default:
		return 0, fmt.Errorf("parakeet: la clave %s debe ser una duración (por ejemplo, 30s), no %T", clave, v)
	}
	if d <= 0 {
		return 0, fmt.Errorf("parakeet: la clave %s debe ser una duración positiva, no %s", clave, d)
	}
	return d, nil
}

// segmentador convierte el bloque segmentador de la configuración en vad.Config. Las
// claves que no se indiquen se quedan con su valor por defecto.
func segmentador(v any) (vad.Config, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return vad.Config{}, fmt.Errorf("parakeet: la clave segmentador debe ser un bloque de configuración, no %T", v)
	}
	cfg := vad.DefaultConfig()
	for clave, valor := range m {
		var err error
		switch clave {
		case "pausa_ms":
			var n int
			if n, err = entero(clave, valor); err == nil {
				cfg.Pausa = time.Duration(n) * time.Millisecond
			}
		case "previo_ms":
			var n int
			if n, err = entero(clave, valor); err == nil {
				cfg.Previo = time.Duration(n) * time.Millisecond
			}
		case "minimo_ms":
			var n int
			if n, err = entero(clave, valor); err == nil {
				cfg.Minimo = time.Duration(n) * time.Millisecond
			}
		case "maximo_s":
			var n int
			if n, err = entero(clave, valor); err == nil {
				cfg.Maximo = time.Duration(n) * time.Second
			}
		default:
			err = fmt.Errorf("parakeet: clave desconocida en segmentador: %s (admite pausa_ms, previo_ms, minimo_ms y maximo_s)", clave)
		}
		if err != nil {
			return vad.Config{}, err
		}
	}
	return cfg, nil
}

// entero lee un valor de configuración como número entero.
func entero(clave string, v any) (int, error) {
	switch n := v.(type) {
	case int:
		return n, nil
	case int64:
		return int(n), nil
	case float64:
		if n == float64(int(n)) {
			return int(n), nil
		}
	}
	return 0, fmt.Errorf("parakeet: la clave %s debe ser un número entero, no %T", clave, v)
}
