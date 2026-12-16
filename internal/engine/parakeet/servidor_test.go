package parakeet

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/pablocuestagarcia/sidetone/internal/audio"
)

// pruebaTB es lo mínimo que necesita el servidor de pruebas. Lo cumplen tanto
// *testing.T como la interfaz de la batería de contrato.
type pruebaTB interface {
	Helper()
	Cleanup(func())
	Fatalf(format string, args ...any)
}

// peticion es lo que el servidor de pruebas ha recibido en una transcripción.
type peticion struct {
	// nombre es el nombre del fichero enviado: "<canal>-<n>.wav".
	nombre string
	// idioma es el valor del campo "language".
	idioma string
	// formato es el valor del campo "response_format".
	formato string
	// muestras es el número de muestras del WAV recibido.
	muestras int
	// canal es el canal al que pertenece la transcripción.
	canal string
	// authorization es la cabecera de autorización, si la hubo.
	authorization string
	// pcm son las muestras del WAV recibido.
	pcm []int16
}

// respuestaFalsa es la respuesta que el servidor devuelve a una transcripción.
type respuestaFalsa struct {
	texto     string
	segmentos []segmento
}

// servidorFalso imita la API del servidor parakeet: GET /health y POST
// /v1/audio/transcriptions. Se puede programar qué responde a cada petición, cuánto tarda
// y con qué código de estado falla.
type servidorFalso struct {
	t   pruebaTB
	dir string
	srv *httptest.Server

	mu         sync.Mutex
	peticiones []peticion
	estado     int
	salud      string
	respuestas []respuestaFalsa
	codigos    []int
	modoFallo  int
	demora     time.Duration
	pedidas    int
	bloqueo    chan struct{}
}

// newServidor levanta un servidor de pruebas y lo para al terminar la prueba.
func newServidor(t pruebaTB) *servidorFalso {
	t.Helper()
	dir, err := os.MkdirTemp("", "sidetone-parakeet")
	if err != nil {
		t.Fatalf("no se puede crear el directorio temporal: %v", err)
	}
	s := &servidorFalso{
		t:      t,
		dir:    dir,
		estado: http.StatusOK,
		salud:  `{"status":"ok"}`,
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	s.srv = httptest.NewServer(http.HandlerFunc(s.servir))
	t.Cleanup(s.srv.Close)
	return s
}

// URL devuelve la dirección del servidor.
func (s *servidorFalso) URL() string { return s.srv.URL }

// Close para el servidor de pruebas.
func (s *servidorFalso) Close() {
	s.srv.Close()
}

// programar añade una respuesta al final de la cola de transcripciones.
func (s *servidorFalso) programar(r respuestaFalsa) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.respuestas = append(s.respuestas, r)
}

// fallar hace que la transcripción que toca devuelva el código dado. Con cada llamada
// se aplaza un fallo: la primera petición falla, la segunda no.
func (s *servidorFalso) fallar(codigo int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.codigos = append(s.codigos, codigo)
}

// fallarSiempre hace que todas las transcripciones devuelvan el código dado hasta que
// se llame con 0.
func (s *servidorFalso) fallarSiempre(codigo int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.modoFallo = codigo
}

// tardar hace que las transcripciones tarden lo indicado.
func (s *servidorFalso) tardar(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.demora = d
}

// bloquear detiene las transcripciones hasta que se llame a liberar.
func (s *servidorFalso) bloquear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bloqueo = make(chan struct{})
}

// liberar deja continuar a las transcripciones bloqueadas.
func (s *servidorFalso) liberar() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bloqueo != nil {
		close(s.bloqueo)
		s.bloqueo = nil
	}
}

// recibidas devuelve las transcripciones que ha recibido el servidor.
func (s *servidorFalso) recibidas() []peticion {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]peticion(nil), s.peticiones...)
}

// servir atiende las dos rutas de la API.
func (s *servidorFalso) servir(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/health":
		s.mu.Lock()
		estado, salud := s.estado, s.salud
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(estado)
		_, _ = w.Write([]byte(salud))
	case "/v1/audio/transcriptions":
		s.transcribir(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// transcribir comprueba el formulario recibido y devuelve la respuesta programada.
func (s *servidorFalso) transcribir(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		http.Error(w, "formulario ilegible", http.StatusBadRequest)
		return
	}
	archivo, cabecera, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "falta el fichero de audio", http.StatusBadRequest)
		return
	}
	defer func() { _ = archivo.Close() }()
	datos, err := io.ReadAll(archivo)
	if err != nil {
		http.Error(w, "no se puede leer el audio", http.StatusBadRequest)
		return
	}
	pcm, err := s.decodificar(datos)
	if err != nil {
		http.Error(w, "wav ilegible: "+err.Error(), http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	s.peticiones = append(s.peticiones, peticion{
		nombre:        cabecera.Filename,
		idioma:        r.FormValue("language"),
		formato:       r.FormValue("response_format"),
		muestras:      len(pcm),
		canal:         canalDe(cabecera.Filename),
		authorization: r.Header.Get("Authorization"),
		pcm:           pcm,
	})
	i := s.pedidas
	s.pedidas++
	var resp respuestaFalsa
	if len(s.respuestas) > 0 {
		if i < len(s.respuestas) {
			resp = s.respuestas[i]
		} else {
			resp = s.respuestas[len(s.respuestas)-1]
		}
	}
	codigo := s.modoFallo
	if i < len(s.codigos) {
		codigo = s.codigos[i]
	}
	demora, bloqueo := s.demora, s.bloqueo
	s.mu.Unlock()

	if bloqueo != nil {
		select {
		case <-bloqueo:
		case <-r.Context().Done():
			return
		}
	}
	if demora > 0 {
		select {
		case <-time.After(demora):
		case <-r.Context().Done():
			return
		}
	}
	if codigo != 0 {
		w.WriteHeader(codigo)
		_, _ = w.Write([]byte(`{"error":"fallo del servidor"}`))
		return
	}
	cuerpo, err := json.Marshal(respuesta{Text: resp.texto, Segments: resp.segmentos})
	if err != nil {
		http.Error(w, "respuesta ilegible", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(cuerpo)
}

// decodificar comprueba que el WAV recibido es válido y devuelve sus muestras.
func (s *servidorFalso) decodificar(datos []byte) ([]int16, error) {
	ruta := filepath.Join(s.dir, "recibido.wav")
	if err := os.WriteFile(ruta, datos, 0o600); err != nil {
		return nil, err
	}
	return audio.ReadWAV(ruta)
}

// canalDe saca el canal del nombre del fichero: "yo-0007.wav" es del canal "yo".
func canalDe(nombre string) string {
	base := strings.TrimSuffix(nombre, ".wav")
	if i := strings.Index(base, "-"); i > 0 {
		return base[:i]
	}
	return base
}
