package record

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// freeBytes es la función que usa CheckSpace para consultar el espacio libre. Se deja
// como variable para que las pruebas simulen un disco lleno sin llenar el disco.
var freeBytes = FreeBytes

// FreeBytes devuelve el espacio libre del sistema de ficheros que contiene path.
func FreeBytes(path string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, fmt.Errorf("record: consultar el espacio libre de %s: %w", path, err)
	}
	if st.Bsize <= 0 {
		return 0, fmt.Errorf("record: tamaño de bloque no válido (%d) en %s", st.Bsize, path)
	}
	bsize := uint64(st.Bsize)
	avail := st.Bavail
	if bsize != 0 && avail > ^uint64(0)/bsize {
		return 0, fmt.Errorf("record: espacio libre de %s desborda uint64", path)
	}
	return avail * bsize, nil
}

// CheckSpace devuelve un error claro si en el sistema de ficheros que contiene path
// queda menos de MinFreeBytes. NewCall no lo llama: lo usa el orquestador al arrancar.
//
// Si la carpeta todavía no existe, se mira la primera que sí exista hacia arriba: la
// carpeta de las llamadas puede no estar creada todavía.
func CheckSpace(path string) error {
	dir := path
	for {
		if _, err := os.Stat(dir); err == nil {
			break
		}
		padre := filepath.Dir(dir)
		if padre == dir {
			break
		}
		dir = padre
	}
	avail, err := freeBytes(dir)
	if err != nil {
		return err
	}
	if avail < MinFreeBytes {
		return fmt.Errorf("record: espacio libre insuficiente en %s: hay %s y se necesitan al menos %s",
			dir, formatBytes(avail), formatBytes(MinFreeBytes))
	}
	return nil
}

// AvisoEspacio devuelve el aviso que hay que mostrar mientras la llamada corre cuando
// el espacio libre baja de WarnFreeBytes, o una cadena vacía si todo va bien. El
// orquestador lo llama cada minuto para no llenar el disco sin avisar.
//
// Si la carpeta no existe, se mira la primera que sí exista hacia arriba, igual que en
// CheckSpace.
func AvisoEspacio(path string) string {
	dir := path
	for {
		if _, err := os.Stat(dir); err == nil {
			break
		}
		padre := filepath.Dir(dir)
		if padre == dir {
			break
		}
		dir = padre
	}
	avail, err := freeBytes(dir)
	if err != nil {
		return ""
	}
	if avail < WarnFreeBytes {
		return fmt.Sprintf("poco disco: %s libres", formatBytes(avail))
	}
	return ""
}

// formatBytes da una cantidad en MB o GB para los mensajes de error.
func formatBytes(n uint64) string {
	if n >= 1<<30 {
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	}
	return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
}
