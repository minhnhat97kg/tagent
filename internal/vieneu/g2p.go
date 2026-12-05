//go:build audiocpp

package vieneu

/*
#cgo linux LDFLAGS: -ldl
#include <dlfcn.h>
#include <stdlib.h>

// sea_g2p_api is sea-g2p's C ABI (sea_g2p.h of github.com/pnnbao97/sea-g2p), looked up at run
// time with dlopen the way audio.cpp loads it, so the library is named by Config, not at build time.
typedef struct {
	void *lib;
	int (*abi_version)(void);
	const char *(*last_error)(void);
	void *(*open)(const char *);
	void (*close)(void *);
	char *(*phonemize)(const void *, const char *, int);
	char *(*punc_norm)(const char *);
	void (*string_free)(char *);
} sea_g2p_api;

static int g2p_load(sea_g2p_api *a, const char *path) {
	a->lib = dlopen(path, RTLD_NOW | RTLD_LOCAL);
	if (a->lib == NULL) {
		return 0;
	}
	a->abi_version = dlsym(a->lib, "sea_g2p_abi_version");
	a->last_error = dlsym(a->lib, "sea_g2p_last_error");
	a->open = dlsym(a->lib, "sea_g2p_open");
	a->close = dlsym(a->lib, "sea_g2p_close");
	a->phonemize = dlsym(a->lib, "sea_g2p_phonemize");
	a->punc_norm = dlsym(a->lib, "sea_g2p_punc_norm");
	a->string_free = dlsym(a->lib, "sea_g2p_string_free");
	return a->abi_version && a->last_error && a->open && a->close && a->phonemize && a->punc_norm && a->string_free;
}
static int g2p_abi(sea_g2p_api *a) { return a->abi_version(); }
static const char *g2p_err(sea_g2p_api *a) { return a->last_error(); }
static void *g2p_open(sea_g2p_api *a, const char *dict) { return a->open(dict); }
static void g2p_close(sea_g2p_api *a, void *h) { a->close(h); }
static char *g2p_phonemize(sea_g2p_api *a, void *h, const char *text, int punc) { return a->phonemize(h, text, punc); }
static char *g2p_punc(sea_g2p_api *a, const char *text) { return a->punc_norm(text); }
static void g2p_free(sea_g2p_api *a, char *s) { a->string_free(s); }
*/
import "C"

import (
	"fmt"
	"unsafe"
)

// g2p is an open sea-g2p: the text front end the model needs (numbers, dates, English, phonemes).
type g2p struct {
	api C.sea_g2p_api
	h   unsafe.Pointer
}

// openG2P loads the sea-g2p library at lib and opens its dictionary sea_g2p.bin at dict.
func openG2P(lib, dict string) (*g2p, error) {
	g := &g2p{}
	p := cstr(lib)
	ok := C.g2p_load(&g.api, p) != 0
	free(p)
	if !ok {
		return nil, fmt.Errorf("sea-g2p: cannot load %s", lib)
	}
	if v := int(C.g2p_abi(&g.api)); v != 1 {
		return nil, fmt.Errorf("sea-g2p: ABI %d, want 1", v)
	}
	d := cstr(dict)
	g.h = C.g2p_open(&g.api, d)
	free(d)
	if g.h == nil {
		return nil, fmt.Errorf("sea-g2p: open %s: %s", dict, g.lastError())
	}
	return g, nil
}

// phrase phonemizes text: normalisation, then G2P. punc applies the trailing-punctuation rule first.
func (g *g2p) phrase(text string, punc bool) (string, error) {
	t := cstr(text)
	defer free(t)
	p := C.int(0)
	if punc {
		p = 1
	}
	r := C.g2p_phonemize(&g.api, g.h, t, p)
	if r == nil {
		return "", fmt.Errorf("sea-g2p: %s", g.lastError())
	}
	defer C.g2p_free(&g.api, r)
	return C.GoString(r), nil
}

// puncNorm applies the trailing-punctuation rule to phonemes.
func (g *g2p) puncNorm(ph string) (string, error) {
	t := cstr(ph)
	defer free(t)
	r := C.g2p_punc(&g.api, t)
	if r == nil {
		return "", fmt.Errorf("sea-g2p: %s", g.lastError())
	}
	defer C.g2p_free(&g.api, r)
	return C.GoString(r), nil
}

func (g *g2p) lastError() string { return C.GoString(C.g2p_err(&g.api)) }

func (g *g2p) close() {
	if g.h != nil {
		C.g2p_close(&g.api, g.h)
		g.h = nil
	}
}
