package main

import (
	"path"
	"strings"
)

// ownModelID is render-config's default HALOGEN_MODEL_ID for an own Flash checkpoint: Halogen's
// family name for Peonist's files, else the folder's name, unless that is also an NPU model's.
// info is the checkpoint's halos.info; npuList is npu-models.list; npuModels HALOGEN_NPU_MODELS.
// A Loom program whose name is an NPU model's answers to <name>-loom.
func ownModelID(name, info, npuList, npuModels string) string {
	family := defaultID
	loom := infoGet(info, "format") == "loom"
	if loom {
		family = name + "-loom"
	}
	switch infoGet(info, "model") {
	case "qwen3.8-27b":
		family = "halogen-qwen3.8-27b"
	case "qwen4-35b-a3b":
		family = "halogen-qwen4-35b-a3b"
	}
	if !loom && strings.HasPrefix(infoGet(info, "repo"), "peonist-ai/") && infoGet(info, "gguf") == "" &&
		infoGet(info, "converted_with") == "" {
		return family
	}
	for _, l := range strings.Split(npuList, "\n") {
		if f := strings.Fields(l); len(f) > 0 && f[0] == name {
			return family
		}
	}
	for _, m := range strings.Split(strings.Trim(npuModels, `"'`), ",") {
		if path.Base(modelForm.ReplaceAllString(strings.TrimSpace(m), "")) == name {
			return family
		}
	}
	return name
}
