// pyidecomp : extracteur d'exécutables PyInstaller + orchestrateur de
// décompilation, 100 % local (aucun accès réseau).
//
// Étapes :
//  1. localise le "cookie" PyInstaller (MEI...) dans l'exécutable
//  2. lit la table des matières (CArchive) et extrait chaque entrée
//  3. reconstruit les en-têtes .pyc manquants (scripts, modules)
//  4. ouvre les archives PYZ (parseur marshal intégré) et extrait les modules
//  5. (option) appelle un décompilateur local (pycdc, decompyle3, uncompyle6)
package main

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ───────────────────────── Format PyInstaller ─────────────────────────

var pyinstMagic = []byte("MEI\x0c\x0b\x0a\x0b\x0e")

// Magic numbers .pyc (secours si aucun PYZ n'est présent), clé = version mineure 3.x
var pycMagics = map[int][]byte{
	6:  {0x33, 0x0d, 0x0d, 0x0a},
	7:  {0x42, 0x0d, 0x0d, 0x0a},
	8:  {0x55, 0x0d, 0x0d, 0x0a},
	9:  {0x61, 0x0d, 0x0d, 0x0a},
	10: {0x6f, 0x0d, 0x0d, 0x0a},
	11: {0xa7, 0x0d, 0x0d, 0x0a},
	12: {0xcb, 0x0d, 0x0d, 0x0a},
	13: {0xf3, 0x0d, 0x0d, 0x0a},
}

type tocEntry struct {
	Pos, CSize, USize uint32
	Compressed        bool
	Type              byte
	Name              string
}

type archive struct {
	data             []byte
	overlayPos       int
	pyMajor, pyMinor int
	pycMagic         []byte
	entries          []tocEntry
}

func openArchive(path string) (*archive, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	idx := bytes.LastIndex(data, pyinstMagic)
	if idx < 0 {
		return nil, errors.New("signature PyInstaller (MEI) introuvable : pas un exécutable PyInstaller, ou fichier modifié/packé")
	}

	// Cookie 2.0 = 24 octets ; 2.1+ = 88 octets (ajoute le nom de la lib Python sur 64 octets)
	cookieSize := 24
	if idx+24+64 <= len(data) && bytes.Contains(data[idx+24:idx+24+64], []byte("python")) {
		cookieSize = 88
	}
	if idx+cookieSize > len(data) {
		return nil, errors.New("cookie PyInstaller tronqué")
	}
	be := binary.BigEndian
	pkgLen := int(int32(be.Uint32(data[idx+8:])))
	tocOff := int(int32(be.Uint32(data[idx+12:])))
	tocLen := int(int32(be.Uint32(data[idx+16:])))
	pyver := int(int32(be.Uint32(data[idx+20:])))

	a := &archive{data: data}
	if pyver >= 100 {
		a.pyMajor, a.pyMinor = pyver/100, pyver%100
	} else {
		a.pyMajor, a.pyMinor = pyver/10, pyver%10
	}

	tail := len(data) - idx - cookieSize
	a.overlayPos = len(data) - (pkgLen + tail)
	tocPos := a.overlayPos + tocOff
	if a.overlayPos < 0 || tocPos < 0 || tocLen < 0 || tocPos+tocLen > len(data) {
		return nil, errors.New("offsets PyInstaller incohérents")
	}

	// Entrées : !IIIIBc (18 octets) + nom terminé par des \0
	p, end := tocPos, tocPos+tocLen
	for p+18 <= end {
		size := int(be.Uint32(data[p:]))
		if size < 18 || p+size > end {
			return nil, errors.New("table des matières corrompue")
		}
		name := bytes.TrimRight(data[p+18:p+size], "\x00")
		a.entries = append(a.entries, tocEntry{
			Pos:        be.Uint32(data[p+4:]),
			CSize:      be.Uint32(data[p+8:]),
			USize:      be.Uint32(data[p+12:]),
			Compressed: data[p+16] == 1,
			Type:       data[p+17],
			Name:       string(name),
		})
		p += size
	}
	a.detectMagic()
	return a, nil
}

func (a *archive) entryData(e tocEntry) ([]byte, error) {
	start := a.overlayPos + int(e.Pos)
	end := start + int(e.CSize)
	if start < 0 || end < start || end > len(a.data) {
		return nil, errors.New("entrée hors limites")
	}
	raw := a.data[start:end]
	if !e.Compressed {
		return raw, nil
	}
	return inflate(raw)
}

func inflate(b []byte) ([]byte, error) {
	zr, err := zlib.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(zr)
}

// Le magic number est recopié depuis l'en-tête d'un PYZ (le plus fiable).
func (a *archive) detectMagic() {
	for _, e := range a.entries {
		if e.Type == 'z' || e.Type == 'Z' {
			if d, err := a.entryData(e); err == nil && len(d) >= 8 && string(d[:4]) == "PYZ\x00" {
				a.pycMagic = append([]byte(nil), d[4:8]...)
				return
			}
		}
	}
	if a.pyMajor == 3 {
		if m, ok := pycMagics[a.pyMinor]; ok {
			a.pycMagic = m
		}
	}
}

// Ajoute l'en-tête .pyc si le code marshalé est « nu ».
func (a *archive) withHeader(d []byte) ([]byte, error) {
	if len(d) >= 4 && d[2] == 0x0d && d[3] == 0x0a {
		return d, nil // en-tête déjà présent
	}
	if a.pycMagic == nil {
		return nil, fmt.Errorf("magic number .pyc inconnu pour Python %d.%d", a.pyMajor, a.pyMinor)
	}
	pad := 8 // ≤ 3.6 : magic + mtime + size
	if a.pyMajor == 3 && a.pyMinor >= 7 {
		pad = 12 // ≥ 3.7 : magic + flags + mtime/hash + size
	}
	out := make([]byte, 0, 4+pad+len(d))
	out = append(out, a.pycMagic...)
	out = append(out, make([]byte, pad)...)
	return append(out, d...), nil
}

// ───────────────────────── PYZ ─────────────────────────

type pyzItem struct {
	name               string
	kind, pos, length int
}

func toInt(v any) int {
	switch t := v.(type) {
	case int64:
		return int(t)
	case bool:
		if t {
			return 1
		}
		return 0
	}
	return -1
}

func pyzItems(v any) ([]pyzItem, error) {
	var pairs []pair
	switch t := v.(type) {
	case []pair:
		pairs = t
	case []any:
		for _, it := range t {
			if tp, ok := it.([]any); ok && len(tp) == 2 {
				pairs = append(pairs, pair{tp[0], tp[1]})
			}
		}
	default:
		return nil, fmt.Errorf("structure de TOC inattendue (%T)", v)
	}
	var out []pyzItem
	for _, p := range pairs {
		name := asString(p.k)
		ok := name != ""
		info, ok2 := p.v.([]any)
		if !ok || !ok2 || len(info) != 3 {
			continue
		}
		out = append(out, pyzItem{name, toInt(info[0]), toInt(info[1]), toInt(info[2])})
	}
	return out, nil
}

func (a *archive) extractPYZ(data []byte, dir string) ([]string, error) {
	if len(data) < 12 || string(data[:4]) != "PYZ\x00" {
		return nil, errors.New("en-tête PYZ invalide")
	}
	off := int(binary.BigEndian.Uint32(data[8:12]))
	if off <= 0 || off >= len(data) {
		return nil, errors.New("offset de TOC PYZ invalide")
	}
	mr := &marshalReader{b: data[off:]}
	v, err := mr.obj(0)
	if err != nil {
		return nil, fmt.Errorf("TOC du PYZ illisible (PYZ chiffré avec --key ?) : %w", err)
	}
	items, err := pyzItems(v)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, it := range items {
		if it.kind < 0 || it.kind >= 2 { // 0 = module, 1 = package ; le reste = données
			continue
		}
		if it.pos < 0 || it.length < 0 || it.pos+it.length > len(data) {
			continue
		}
		raw, err := inflate(data[it.pos : it.pos+it.length])
		if err != nil {
			fmt.Fprintf(os.Stderr, "  ! %s : %v\n", it.name, err)
			continue
		}
		rel := strings.ReplaceAll(it.name, ".", "/")
		if it.kind == 1 {
			rel += "/__init__"
		}
		path, err := safeJoin(dir, rel+".pyc")
		if err != nil {
			fmt.Fprintf(os.Stderr, "  ! %v\n", err)
			continue
		}
		pyc, err := a.withHeader(raw)
		if err != nil {
			return out, err
		}
		if err := writeFile(path, pyc); err != nil {
			return out, err
		}
		out = append(out, path)
	}
	return out, nil
}

// ───────────────────────── Utilitaires ─────────────────────────

// Empêche toute écriture en dehors du dossier de sortie (path traversal).
func safeJoin(base, name string) (string, error) {
	name = strings.ReplaceAll(name, "\\", "/")
	full := filepath.Join(base, filepath.FromSlash(name))
	rel, err := filepath.Rel(base, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("chemin suspect ignoré : %q", name)
	}
	return full, nil
}

func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// Scripts/modules générés par PyInstaller lui-même (pas le code de la cible).
func isStub(path string) bool {
	b := filepath.Base(path)
	return strings.HasPrefix(b, "pyi_") || strings.HasPrefix(b, "pyiboot") || strings.HasPrefix(b, "pyimod")
}

// ───────────────────────── main ─────────────────────────

type outFile struct{ path, kind string }

func main() {
	outDir := flag.String("o", "", "dossier de sortie (défaut : <fichier>_extracted)")
	list := flag.Bool("list", false, "affiche seulement la table des matières")
	fAll := flag.Bool("all", false, "TOUT : extrait les .pyc et les .pyz, puis les décompile en .py")
	fDec := flag.Bool("decompile", false, "extrait les .pyc ET les .pyz (sans les décompiler)")
	fPyc := flag.Bool("pyc", false, "extrait seulement les .pyc (script principal + modules)")
	fPyz := flag.Bool("pyz", false, "extrait seulement le contenu des .pyz")
	fData := flag.Bool("data", false, "écrit aussi les binaires/données embarqués (dll, fichiers…)")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage : %s [options] <executable>\n\n", filepath.Base(os.Args[0]))
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() < 1 {
		flag.Usage()
		os.Exit(2)
	}
	file := flag.Arg(0)
	if flag.NArg() > 1 { // autorise « prog app.exe -all »
		flag.CommandLine.Parse(flag.Args()[1:])
	}

	wantPYC := *fAll || *fDec || *fPyc
	wantPYZ := *fAll || *fDec || *fPyz
	wantPY := *fAll
	if !wantPYC && !wantPYZ && !*list {
		wantPYC, wantPYZ = true, true // sans option : comme -decompile
	}

	a, err := openArchive(file)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Erreur :", err)
		os.Exit(1)
	}
	fmt.Printf("PyInstaller détecté — Python %d.%d — %d entrées\n", a.pyMajor, a.pyMinor, len(a.entries))

	if *list {
		for _, e := range a.entries {
			fmt.Printf("%c  %9d  %9d  %s\n", e.Type, e.CSize, e.USize, e.Name)
		}
		return
	}

	dir := *outDir
	if dir == "" {
		dir = strings.TrimSuffix(file, filepath.Ext(file)) + "_extracted"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "Erreur :", err)
		os.Exit(1)
	}

	var files []outFile
	nPyc, nPyz := 0, 0
	for _, e := range a.entries {
		switch e.Type {
		case 'd', 'o':
			continue

		case 's', 'm', 'M': // script d'entrée / modules → .pyc
			if !wantPYC {
				continue
			}
			data, err := a.entryData(e)
			if err != nil {
				fmt.Fprintf(os.Stderr, "  ! %s : %v\n", e.Name, err)
				continue
			}
			path, err := safeJoin(dir, "pyc/"+e.Name+".pyc")
			if err != nil {
				fmt.Fprintf(os.Stderr, "  ! %v\n", err)
				continue
			}
			pyc, err := a.withHeader(data)
			if err != nil {
				fmt.Fprintf(os.Stderr, "  ! %s : %v\n", e.Name, err)
				continue
			}
			if err := writeFile(path, pyc); err != nil {
				fmt.Fprintf(os.Stderr, "  ! %v\n", err)
				continue
			}
			kind := "module"
			if e.Type == 's' {
				kind = "script"
			}
			files = append(files, outFile{path, kind})
			nPyc++

		case 'z', 'Z': // archive PYZ
			if !wantPYZ {
				continue
			}
			data, err := a.entryData(e)
			if err != nil {
				fmt.Fprintf(os.Stderr, "  ! %s : %v\n", e.Name, err)
				continue
			}
			sub := strings.TrimSuffix(e.Name, filepath.Ext(e.Name))
			pyzDir, err := safeJoin(dir, "pyz/"+sub)
			if err != nil {
				fmt.Fprintf(os.Stderr, "  ! %v\n", err)
				continue
			}
			got, err := a.extractPYZ(data, pyzDir)
			if err != nil {
				fmt.Fprintf(os.Stderr, "  ! PYZ %s : %v\n", e.Name, err)
			}
			fmt.Printf("PYZ %s : %d modules extraits\n", e.Name, len(got))
			for _, g := range got {
				files = append(files, outFile{g, "pyz"})
			}
			nPyz += len(got)

		default: // binaires / données
			if !*fData {
				continue
			}
			data, err := a.entryData(e)
			if err != nil {
				fmt.Fprintf(os.Stderr, "  ! %s : %v\n", e.Name, err)
				continue
			}
			path, err := safeJoin(dir, "data/"+e.Name)
			if err != nil {
				fmt.Fprintf(os.Stderr, "  ! %v\n", err)
				continue
			}
			if err := writeFile(path, data); err != nil {
				fmt.Fprintf(os.Stderr, "  ! %v\n", err)
			}
		}
	}

	fmt.Printf("\nExtraction : %d .pyc + %d modules PYZ dans %s\n", nPyc, nPyz, dir)
	for _, f := range files {
		if f.kind == "script" && !isStub(f.path) {
			fmt.Printf("Point d'entrée probable : %s\n", f.path)
		}
	}
	if !wantPY {
		return
	}

	// ── .pyc → .py (décompilateur intégré, aucune dépendance) ──
	if !(a.pyMajor == 3 && a.pyMinor == 12) {
		fmt.Fprintf(os.Stderr, "\nLe décompilateur intégré gère pour l'instant Python 3.12 ; cet exécutable utilise Python %d.%d.\n", a.pyMajor, a.pyMinor)
		fmt.Fprintf(os.Stderr, "Les .pyc/.pyz sont extraits dans %s (le support d'une autre version demande sa table d'opcodes).\n", dir)
		os.Exit(1)
	}
	fmt.Println("\nDécompilation intégrée (Python 3.12)…")
	okFiles, badFiles := 0, 0
	for _, f := range files {
		if isStub(f.path) {
			continue
		}
		rel, err := filepath.Rel(dir, f.path)
		if err != nil {
			continue
		}
		rel = strings.TrimPrefix(filepath.ToSlash(rel), "pyc/")
		pyPath := filepath.Join(dir, "py", filepath.FromSlash(strings.TrimSuffix(rel, ".pyc")+".py"))
		src, err := decompileFile(f.path)
		if err != nil {
			badFiles++
			fmt.Fprintf(os.Stderr, "  ! %s : %v\n", filepath.Base(f.path), err)
			continue
		}
		if err := writeFile(pyPath, []byte(src)); err != nil {
			fmt.Fprintf(os.Stderr, "  ! %v\n", err)
			continue
		}
		okFiles++
	}
	fmt.Printf("Fichiers : %d décompilés, %d en erreur — code Python dans %s\n", okFiles, badFiles, filepath.Join(dir, "py"))
	fmt.Printf("Fonctions : %d reconstruites, %d remplacées par leur désassemblage (commentaires '# <décompilation impossible…>')\n", decStats.ok, decStats.bad)
	if okFiles == 0 {
		os.Exit(1)
	}
}

// decompileFile lit un .pyc et renvoie le code source reconstruit.
func decompileFile(path string) (src string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("erreur interne : %v", r)
		}
	}()
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	co, err := loadPyc(data)
	if err != nil {
		return "", err
	}
	return decompileModule(co), nil
}