package test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"deploystackr/pkg/api"
	"deploystackr/pkg/config"
	"deploystackr/pkg/deployer"
	"deploystackr/pkg/indexer"
	"deploystackr/pkg/plugin"
	"deploystackr/pkg/store"
)

func TestEndToEndPluginIndexerAndAPI(t *testing.T) {
	tmpDir, repoDir := setupLocalGitRepo(t)
	defer os.RemoveAll(tmpDir)

	pluginsDir := filepath.Join(tmpDir, "plugins")
	if err := os.MkdirAll(pluginsDir, 0755); err != nil {
		t.Fatal(err)
	}

	manifestResp := `{"ok":true,"result":{"api_version":"deploystackr.plugin/v1","id":"repo-meta","name":"Repo Meta","version":"1.0.0","hooks":[{"event":"service.indexed"}],"ui":{"slots":[{"id":"pill","slot":"service.meta.pill","label":"Meta","bind":"/note"}]}}}`
	wasmBytes := buildMinimalIntegrationWasm(
		manifestResp,
		`{"ok":true,"result":{"service":{"note":"verified"},"environments":{"staging":{"badge":"ok"}}}}`,
	)
	wasmPath := filepath.Join(pluginsDir, "repo-meta.wasm")
	if err := os.WriteFile(wasmPath, wasmBytes, 0644); err != nil {
		t.Fatal(err)
	}

	manifest, err := plugin.ValidateWasmFile(context.Background(), wasmPath)
	if err != nil || manifest.ID != "repo-meta" {
		t.Fatalf("ValidateWasmFile failed: manifest=%+v err=%v", manifest, err)
	}

	cfg := &config.Config{
		Version: "1",
		GitOps:  config.GitOpsConfig{Repo: repoDir, Branch: "main"},
		Plugins: &config.PluginsConfig{Dir: pluginsDir},
		Services: map[string]*config.ServiceConfig{
			"billing-service": {
				DisplayName: "Billing Service",
				Source: config.SourceConfig{
					Type:       "git_tags",
					Repository: repoDir,
					Filter:     "^v[0-9]+",
				},
				Context: config.ContextConfig{Repo: repoDir},
				Environments: map[string]*config.EnvironmentConfig{
					"staging": {
						Repo:   repoDir,
						Branch: "main",
						Target: config.TargetConfig{
							File: "apps/staging/billing/values.yaml",
							Path: "$.image.tag",
						},
						WriteStrategy: config.WriteStrategy{Mode: "direct"},
					},
				},
			},
		},
	}

	memStore := store.NewMemoryStore()
	idx, err := indexer.NewIndexer(cfg, memStore, filepath.Join(tmpDir, "clones"))
	if err != nil {
		t.Fatal(err)
	}
	depMgr := deployer.NewManager(cfg, memStore, idx, filepath.Join(tmpDir, "promotions"))

	pm := plugin.NewManager(cfg, pluginsDir, plugin.HostDeps{
		Config:  cfg,
		Indexer: idx,
		Store:   memStore,
	})
	defer pm.Close(context.Background())
	if err := pm.LoadAll(context.Background()); err != nil {
		t.Fatalf("LoadAll failed: %v", err)
	}

	idx.SetOnConfigReload(func(updated *config.Config) {
		pm.ReloadConfig(context.Background(), updated)
	})
	idx.SetOnServiceIndexed(func(ctx context.Context, serviceName string) {
		if svcCfg, ok := cfg.Services[serviceName]; ok && svcCfg != nil {
			pm.TriggerServiceEnrichment(ctx, serviceName, map[string]any{
				"service": serviceName,
				"source":  svcCfg.Source,
				"context": svcCfg.Context,
			})
		}
	})

	if err := idx.ReindexAll(context.Background()); err != nil {
		t.Fatalf("ReindexAll failed: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(pm.AttachServicePlugins("billing-service")) > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	srv := api.NewServer(cfg, memStore, idx, depMgr, nil, pm)
	ts := httptest.NewServer(srv)
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/services")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	var svcs []api.ServiceResponse
	if err := json.NewDecoder(resp.Body).Decode(&svcs); err != nil {
		t.Fatal(err)
	}
	if len(svcs) != 1 || svcs[0].Environments["staging"].ActiveVersion != "v1.1.0" {
		t.Fatalf("unexpected core service data: %+v", svcs)
	}
	if string(svcs[0].Plugins["repo-meta"].Data) != `{"note":"verified"}` {
		t.Fatalf("expected repo-meta plugin enrichment, got: %+v", svcs[0].Plugins)
	}
	if string(svcs[0].Environments["staging"].Plugins["repo-meta"].Data) != `{"badge":"ok"}` {
		t.Fatalf("expected repo-meta env enrichment, got: %+v", svcs[0].Environments["staging"].Plugins)
	}
}

func buildMinimalIntegrationWasm(manifestResp, enrichResp string) []byte {
	appendULEB := func(buf *bytes.Buffer, v uint32) {
		for {
			b := byte(v & 0x7f)
			v >>= 7
			if v != 0 {
				b |= 0x80
			}
			buf.WriteByte(b)
			if v == 0 {
				break
			}
		}
	}
	appendSLEB := func(buf *bytes.Buffer, v int32) {
		for {
			b := byte(v & 0x7f)
			v >>= 7
			done := (v == 0 && (b&0x40) == 0) || (v == -1 && (b&0x40) != 0)
			if !done {
				b |= 0x80
			}
			buf.WriteByte(b)
			if done {
				break
			}
		}
	}
	appendSection := func(out *bytes.Buffer, id byte, content []byte) {
		out.WriteByte(id)
		appendULEB(out, uint32(len(content)))
		out.Write(content)
	}
	appendName := func(buf *bytes.Buffer, s string) {
		appendULEB(buf, uint32(len(s)))
		buf.WriteString(s)
	}
	emitPacked := func(buf *bytes.Buffer, ptr, length uint32) {
		packed := int64((uint64(ptr) << 32) | uint64(length))
		buf.WriteByte(0x42)
		for {
			b := byte(packed & 0x7f)
			packed >>= 7
			done := (packed == 0 && (b&0x40) == 0) || (packed == -1 && (b&0x40) != 0)
			if !done {
				b |= 0x80
			}
			buf.WriteByte(b)
			if done {
				break
			}
		}
		buf.WriteByte(0x0f)
	}

	var dataBuf bytes.Buffer
	offset := uint32(0x0400)
	needle := `"manifest"`
	np := offset
	dataBuf.WriteString(needle)
	mp := offset + uint32(dataBuf.Len())
	dataBuf.WriteString(manifestResp)
	ep := offset + uint32(dataBuf.Len())
	dataBuf.WriteString(enrichResp)

	var typeSec, funcSec, memSec, expSec, codeSec, dataSec bytes.Buffer
	appendULEB(&typeSec, 2)
	typeSec.Write([]byte{0x60, 1, 0x7f, 1, 0x7f})
	typeSec.Write([]byte{0x60, 2, 0x7f, 0x7f, 1, 0x7e})

	appendULEB(&funcSec, 2)
	appendULEB(&funcSec, 0)
	appendULEB(&funcSec, 1)

	appendULEB(&memSec, 1)
	memSec.WriteByte(0x00)
	appendULEB(&memSec, 4)

	appendULEB(&expSec, 3)
	appendName(&expSec, "memory")
	expSec.WriteByte(0x02)
	appendULEB(&expSec, 0)
	appendName(&expSec, "ds_alloc")
	expSec.WriteByte(0x00)
	appendULEB(&expSec, 0)
	appendName(&expSec, "ds_call")
	expSec.WriteByte(0x00)
	appendULEB(&expSec, 1)

	var allocBody bytes.Buffer
	allocBody.Write([]byte{0x00, 0x41})
	appendSLEB(&allocBody, 0x8000)
	allocBody.WriteByte(0x0b)

	var callBody bytes.Buffer
	appendULEB(&callBody, 1)
	appendULEB(&callBody, 3)
	callBody.WriteByte(0x7f)
	callBody.Write([]byte{0x20, 0x01})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, int32(len(needle)))
	callBody.Write([]byte{0x4f, 0x04, 0x40, 0x41, 0x00, 0x21, 0x02, 0x02, 0x40, 0x03, 0x40, 0x20, 0x02, 0x20, 0x01})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, int32(len(needle)))
	callBody.Write([]byte{0x6b, 0x4b, 0x0d, 0x01, 0x41, 0x01, 0x21, 0x04, 0x41, 0x00, 0x21, 0x03, 0x02, 0x40, 0x03, 0x40, 0x20, 0x03})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, int32(len(needle)))
	callBody.Write([]byte{0x4f, 0x0d, 0x01, 0x20, 0x00, 0x20, 0x02, 0x6a, 0x20, 0x03, 0x6a, 0x2d, 0x00, 0x00})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, int32(np))
	callBody.Write([]byte{0x20, 0x03, 0x6a, 0x2d, 0x00, 0x00, 0x47, 0x04, 0x40, 0x41, 0x00, 0x21, 0x04, 0x0c, 0x02, 0x0b})
	callBody.Write([]byte{0x20, 0x03, 0x41, 0x01, 0x6a, 0x21, 0x03, 0x0c, 0x00, 0x0b, 0x0b, 0x20, 0x04, 0x04, 0x40})
	emitPacked(&callBody, mp, uint32(len(manifestResp)))
	callBody.Write([]byte{0x0b, 0x20, 0x02, 0x41, 0x01, 0x6a, 0x21, 0x02, 0x0c, 0x00, 0x0b, 0x0b, 0x0b})
	emitPacked(&callBody, ep, uint32(len(enrichResp)))
	callBody.WriteByte(0x0b)

	appendULEB(&codeSec, 2)
	appendULEB(&codeSec, uint32(allocBody.Len()))
	codeSec.Write(allocBody.Bytes())
	appendULEB(&codeSec, uint32(callBody.Len()))
	codeSec.Write(callBody.Bytes())

	appendULEB(&dataSec, 1)
	dataSec.WriteByte(0x00)
	dataSec.WriteByte(0x41)
	appendSLEB(&dataSec, int32(offset))
	dataSec.WriteByte(0x0b)
	appendULEB(&dataSec, uint32(dataBuf.Len()))
	dataSec.Write(dataBuf.Bytes())

	var out bytes.Buffer
	out.Write([]byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00})
	appendSection(&out, 1, typeSec.Bytes())
	appendSection(&out, 3, funcSec.Bytes())
	appendSection(&out, 5, memSec.Bytes())
	appendSection(&out, 7, expSec.Bytes())
	appendSection(&out, 10, codeSec.Bytes())
	appendSection(&out, 11, dataSec.Bytes())
	return out.Bytes()
}
