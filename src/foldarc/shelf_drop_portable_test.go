//go:build !windows || portable

package main

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPortableShelfDestination(t *testing.T) {
	a := newShelfTest(t)
	a.cfg.Station.State = activated
	a.plugins.next = time.Now().Add(time.Hour)
	a.emptyWorkspace()
	s := &localSession{app: a, host: "localhost", secret: "isolated"}
	data := previewZip(t, map[string]string{"x.txt": "test"})
	post := func(root int, visit uint64) int {
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		part, err := form.CreateFormFile("f/sample.zip", "sample.zip")
		must(t, err)
		_, err = part.Write(data)
		must(t, err)
		must(t, form.Close())
		req := httptest.NewRequest("POST", fmt.Sprintf("http://localhost/paste?tree=1&shelf=%d&visit=%d", root, visit), &body)
		req.Header.Set("X-FoldArc", s.secret)
		req.Header.Set("Content-Type", form.FormDataContentType())
		req.Header.Set("Origin", "http://localhost")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w.Code
	}
	target := shelfBase + stationID
	if post(target, a.v.Visit+1) != http.StatusConflict || post(shelfBase+clipID, a.v.Visit) != http.StatusConflict {
		t.Fatal("accepted stale or unsupported destination")
	}
	if post(target, a.v.Visit) != http.StatusNoContent {
		t.Fatal("shelf upload rejected")
	}
	awaitOpen(t, a)
	if !a.v.Vacant || len(a.tabs) != 0 {
		t.Fatal("archive upload was opened")
	}
	store, e := a.cfg.store(stationID)
	must(t, e)
	got, e := os.ReadFile(filepath.Join(store.files, "sample.zip"))
	must(t, e)
	if !bytes.Equal(data, got) {
		t.Fatal("stored a transient path or wrong data")
	}
	a.cfg.Station.State = installedOff
	if post(target, a.v.Visit) != http.StatusConflict {
		t.Fatal("stale row accepted upload after disable")
	}
}
