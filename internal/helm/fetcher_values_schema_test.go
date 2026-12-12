// fetcher_values_schema_test.go — FetchValuesSchema hands back the chart's
// OWN values.schema.json (never a subchart's), says found=false when there
// is none, and does not download the archive twice for the same version.
// Served by httptest; no real network.
package helm

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func schemaTestArchive(t *testing.T, files map[string]string, order []string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range order {
		body := files[name]
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFetchValuesSchema_OwnSchemaOnly(t *testing.T) {
	// 1.0.0: a subchart's schema comes FIRST in the archive, then the
	// chart's own. 2.0.0: only a subchart has a schema.
	withSchema := schemaTestArchive(t, map[string]string{
		"demo/Chart.yaml":                    "name: demo\nversion: 1.0.0\n",
		"demo/values.yaml":                   "a: 1\n",
		"demo/charts/sub/values.schema.json": `{"title":"sub"}`,
		"demo/values.schema.json":            `{"title":"own"}`,
	}, []string{"demo/Chart.yaml", "demo/values.yaml", "demo/charts/sub/values.schema.json", "demo/values.schema.json"})
	subOnly := schemaTestArchive(t, map[string]string{
		"demo/Chart.yaml":                    "name: demo\nversion: 2.0.0\n",
		"demo/values.yaml":                   "a: 1\n",
		"demo/charts/sub/values.schema.json": `{"title":"sub"}`,
	}, []string{"demo/Chart.yaml", "demo/values.yaml", "demo/charts/sub/values.schema.json"})

	var downloads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.yaml":
			_, _ = w.Write([]byte("apiVersion: v1\nentries:\n  demo:\n  - version: 1.0.0\n    urls: [demo-1.0.0.tgz]\n  - version: 2.0.0\n    urls: [demo-2.0.0.tgz]\n"))
		case "/demo-1.0.0.tgz":
			downloads.Add(1)
			_, _ = w.Write(withSchema)
		case "/demo-2.0.0.tgz":
			downloads.Add(1)
			_, _ = w.Write(subOnly)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	f := NewFetcherWithClient(srv.Client())
	ctx := context.Background()

	schema, found, err := f.FetchValuesSchema(ctx, srv.URL, "demo", "1.0.0")
	if err != nil || !found || string(schema) != `{"title":"own"}` {
		t.Fatalf("1.0.0: schema=%q found=%v err=%v, want the chart's own schema", schema, found, err)
	}
	schema, found, err = f.FetchValuesSchema(ctx, srv.URL, "demo", "2.0.0")
	if err != nil || found || schema != nil {
		t.Fatalf("2.0.0: schema=%q found=%v err=%v, want none (a subchart's schema is not the chart's)", schema, found, err)
	}
	before := downloads.Load()
	if _, _, err := f.FetchValuesSchema(ctx, srv.URL, "demo", "1.0.0"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.FetchValuesSchema(ctx, srv.URL, "demo", "2.0.0"); err != nil {
		t.Fatal(err)
	}
	if downloads.Load() != before {
		t.Errorf("a second ask for the same version downloaded the archive again")
	}
}
