package api

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/telaio/telaio/internal/compiler"
	"github.com/telaio/telaio/internal/engine"
	"github.com/telaio/telaio/internal/store"
)

// RefModInfo describes a pre-encoded RefMod safetensors asset discovered in $TELA_MODELS/refmods/.
type RefModInfo struct {
	Name        string `json:"name"`
	Label       string `json:"label,omitempty"`
	Kind        string `json:"kind,omitempty"` // image | video | audio | bundle
	Concept     string `json:"concept,omitempty"`
	Description string `json:"description,omitempty"`
	SizeBytes   int64  `json:"size_bytes"`
	Members     int    `json:"members,omitempty"`
	Source      string `json:"source"` // disk | mock
}

// RecipeView merges curated built-in studio presets with user-saved SQLite recipes.
type RecipeView struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Mode      string          `json:"mode"`
	Params    json.RawMessage `json:"params"`
	Pinned    bool            `json:"pinned"`
	Builtin   bool            `json:"builtin"`
	CreatedAt int64           `json:"created_at"`
}

var builtinRecipes = []RecipeView{
	{
		ID:      "builtin_h3_anyflow2_ref2va",
		Name:    "AnyFlow 2.0 · 4-Step Ref2VA",
		Mode:    "video",
		Pinned:  true,
		Builtin: true,
		Params: json.RawMessage(`{
			"mode":"video",
			"checkpoint":"minimax-h3-ref2va-int4.safetensors",
			"loras":[{"name":"anyflow2_h3_ref2va_33b_4step_bf16.safetensors","strength":1.0,"mode":"branch"}],
			"sampler":"euler",
			"steps":4,
			"cfg":1.0,
			"shift":"12/3",
			"size":"736x1312",
			"frames":73,
			"spark":"on",
			"audio":"generate"
		}`),
	},
	{
		ID:      "builtin_h3_lightx2v_fl2va",
		Name:    "LightX2V · 8-Step FL2VA T2V",
		Mode:    "video",
		Pinned:  true,
		Builtin: true,
		Params: json.RawMessage(`{
			"mode":"video",
			"checkpoint":"minimax-h3-fl2va-int4.safetensors",
			"loras":[{"name":"minimax_h3_fl2v_turbo_8step_v1.0_comfyui_bf16.safetensors","strength":1.0,"mode":"branch"}],
			"sampler":"euler",
			"steps":8,
			"cfg":1.0,
			"shift":"6/3",
			"size":"1312x736",
			"frames":73,
			"spark":"on",
			"audio":"generate"
		}`),
	},
	{
		ID:      "builtin_swap_viggle_6step",
		Name:    "Viggle Remake · 6-Step Swap",
		Mode:    "swap",
		Pinned:  true,
		Builtin: true,
		Params: json.RawMessage(`{
			"mode":"swap",
			"checkpoint":"viggle-remake-swap-int4.safetensors",
			"remake":true,
			"remake_variant":"swap",
			"pins":"none,0",
			"sampler":"euler",
			"steps":6,
			"cfg":1.0,
			"spark":"on",
			"audio":"forced"
		}`),
	},
	{
		ID:      "builtin_ideogram46_edit",
		Name:    "Ideogram 4.6 · Snapback Edit",
		Mode:    "image",
		Pinned:  true,
		Builtin: true,
		Params: json.RawMessage(`{
			"mode":"image",
			"checkpoint":"ideogram_4.6_int8_convrot.safetensors",
			"sampler":"euler",
			"steps":12,
			"cfg":1.0,
			"snapback":true,
			"dit_quant":"int8",
			"text_quant":"int8"
		}`),
	},
	{
		ID:      "builtin_relayvsr_x2",
		Name:    "RelayVSR ×2 · Fast 2D/3D Upscale",
		Mode:    "upscale",
		Pinned:  true,
		Builtin: true,
		Params: json.RawMessage(`{
			"mode":"upscale",
			"post_upscale":{"model":"relayvsr-x2","scale":2,"quant":"int8"}
		}`),
	},
}

func (s *Server) handleRefModsList(w http.ResponseWriter, r *http.Request) {
	seen := make(map[string]bool)
	var out []RefModInfo

	for _, root := range s.cfg.ModelRoots() {
		dir := filepath.Join(root, "refmods")
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".safetensors") {
				continue
			}
			name := e.Name()
			if seen[name] {
				continue
			}
			seen[name] = true
			fullPath := filepath.Join(dir, name)
			info := parseRefModSafetensors(fullPath, name)
			out = append(out, info)
		}
	}

	if s.cfg.Mock {
		if diag, err := s.sup.Diagnose(r.Context(), false); err == nil {
			for _, name := range diag.Inventory.RefMods {
				if seen[name] {
					continue
				}
				seen[name] = true
				out = append(out, RefModInfo{
					Name:        name,
					Label:       strings.TrimSuffix(name, filepath.Ext(name)),
					Kind:        "image",
					Concept:     "subject",
					Description: "Mock pre-encoded RefMod fixture",
					SizeBytes:   28 << 20,
					Source:      "mock",
				})
			}
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	if out == nil {
		out = []RefModInfo{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"refmods": out})
}

func (s *Server) handleRefModBake(w http.ResponseWriter, r *http.Request) {
	var body struct {
		MediaID       string `json:"media_id"`
		OutputName    string `json:"output_name"`
		Label         string `json:"label,omitempty"`
		Concept       string `json:"concept,omitempty"`
		Description   string `json:"description,omitempty"`
		Retention     string `json:"retention,omitempty"`
		Dtype         string `json:"dtype,omitempty"`
		MaskMediaID   string `json:"mask_media_id,omitempty"`
		SizeSpec      string `json:"size_spec,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid refmod bake JSON: "+err.Error())
		return
	}

	req := compiler.CompileRequest{
		Mode:              "refmod",
		Refs:              []compiler.RefInput{{MediaID: body.MediaID, SizeSpec: body.SizeSpec}},
		RefModOutputName:  body.OutputName,
		RefModLabel:       body.Label,
		RefModConcept:     body.Concept,
		RefModDescription: body.Description,
		RefModRetention:   body.Retention,
		RefModDtype:       body.Dtype,
		RefModMaskMediaID: body.MaskMediaID,
	}
	job, compiled, err := s.jobs.Submit(r.Context(), req)
	if err != nil {
		if errors.Is(err, engine.ErrCompileInvalid) {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"error": map[string]string{
					"code":    "compile_invalid",
					"message": "refmod bake request failed upfront validation",
				},
				"compile": compiled,
			})
			return
		}
		writeError(w, http.StatusInternalServerError, "refmod_submit_error", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"job":     job,
		"compile": compiled,
	})
}

func (s *Server) handleRecipesList(w http.ResponseWriter, r *http.Request) {
	mode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("mode")))
	userRecipes, err := s.store.ListRecipes(r.Context(), mode)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_recipes_error", err.Error())
		return
	}

	out := make([]RecipeView, 0, len(builtinRecipes)+len(userRecipes))
	for _, b := range builtinRecipes {
		if mode == "" || b.Mode == mode {
			out = append(out, b)
		}
	}
	for _, u := range userRecipes {
		params := json.RawMessage(u.ParamsJSON)
		if !json.Valid(params) {
			params = json.RawMessage(`{}`)
		}
		out = append(out, RecipeView{
			ID:        u.ID,
			Name:      u.Name,
			Mode:      u.Mode,
			Params:    params,
			Pinned:    u.Pinned,
			Builtin:   false,
			CreatedAt: u.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"recipes": out})
}

func (s *Server) handleRecipeUpsert(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID     string          `json:"id,omitempty"`
		Name   string          `json:"name"`
		Mode   string          `json:"mode"`
		Params json.RawMessage `json:"params"`
		Pinned bool            `json:"pinned,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid recipe JSON: "+err.Error())
		return
	}
	name := strings.TrimSpace(body.Name)
	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if name == "" {
		writeError(w, http.StatusBadRequest, "invalid_recipe", "recipe name is required")
		return
	}
	switch mode {
	case "video", "swap", "image", "upscale":
	default:
		writeError(w, http.StatusBadRequest, "invalid_recipe", "recipe mode must be one of video, swap, image, upscale")
		return
	}
	if len(body.Params) == 0 || !json.Valid(body.Params) {
		writeError(w, http.StatusBadRequest, "invalid_recipe", "recipe params must be valid JSON")
		return
	}
	id := strings.TrimSpace(body.ID)
	if id == "" {
		id = newRecipeID()
	}
	if strings.HasPrefix(id, "builtin_") {
		writeError(w, http.StatusBadRequest, "invalid_recipe", "cannot overwrite built-in preset ID")
		return
	}

	rec := store.Recipe{
		ID:         id,
		Name:       name,
		Mode:       mode,
		ParamsJSON: string(body.Params),
		Pinned:     body.Pinned,
		CreatedAt:  time.Now().Unix(),
	}
	if err := s.store.UpsertRecipe(r.Context(), rec); err != nil {
		writeError(w, http.StatusInternalServerError, "save_recipe_error", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, RecipeView{
		ID:        rec.ID,
		Name:      rec.Name,
		Mode:      rec.Mode,
		Params:    body.Params,
		Pinned:    rec.Pinned,
		Builtin:   false,
		CreatedAt: rec.CreatedAt,
	})
}

func (s *Server) handleRecipeDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if strings.HasPrefix(id, "builtin_") {
		writeError(w, http.StatusBadRequest, "builtin_recipe", "cannot delete built-in preset")
		return
	}
	if err := s.store.DeleteRecipe(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "recipe not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "delete_recipe_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
}

// parseRefModSafetensors reads the 8-byte little-endian header length + JSON header of a .safetensors
// file in pure Go without reading tensor data, extracting __metadata__.refmod_meta / audio_refmod_meta.
func parseRefModSafetensors(fullPath, name string) RefModInfo {
	info := RefModInfo{
		Name:   name,
		Label:  strings.TrimSuffix(name, filepath.Ext(name)),
		Source: "disk",
	}
	fi, err := os.Stat(fullPath)
	if err != nil {
		return info
	}
	info.SizeBytes = fi.Size()

	f, err := os.Open(fullPath)
	if err != nil {
		return info
	}
	defer f.Close()

	var lenBuf [8]byte
	if _, err := io.ReadFull(f, lenBuf[:]); err != nil {
		return info
	}
	headerLen := binary.LittleEndian.Uint64(lenBuf[:])
	// Guard against malformed headers (> 16 MiB).
	if headerLen == 0 || headerLen > (16<<20) || int64(8+headerLen) > fi.Size() {
		return info
	}
	hdrBytes := make([]byte, headerLen)
	if _, err := io.ReadFull(f, hdrBytes); err != nil {
		return info
	}

	var rawHdr struct {
		Metadata map[string]string `json:"__metadata__"`
	}
	if err := json.Unmarshal(hdrBytes, &rawHdr); err != nil || rawHdr.Metadata == nil {
		return info
	}

	metaStr := rawHdr.Metadata["refmod_meta"]
	if metaStr == "" {
		metaStr = rawHdr.Metadata["audio_refmod_meta"]
	}
	if metaStr == "" {
		return info
	}

	var rm struct {
		Name        string            `json:"name"`
		Label       string            `json:"label"`
		Kind        string            `json:"kind"`
		Concept     string            `json:"concept"`
		Description string            `json:"description"`
		Members     []json.RawMessage `json:"members"`
	}
	if err := json.Unmarshal([]byte(metaStr), &rm); err != nil {
		return info
	}
	if rm.Label != "" {
		info.Label = rm.Label
	} else if rm.Name != "" {
		info.Label = rm.Name
	}
	info.Kind = rm.Kind
	info.Concept = rm.Concept
	info.Description = rm.Description
	info.Members = len(rm.Members)
	return info
}

func newRecipeID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return fmt.Sprintf("rcp_%d_%s", time.Now().UnixMilli(), hex.EncodeToString(b))
}
