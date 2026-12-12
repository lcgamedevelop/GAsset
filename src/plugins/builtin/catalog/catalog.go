package catalog

import "github.com/lcgamedevelop/GAsset/src/sdk"

func Builtins() []sdk.Manifest {
	module := func(id, name string, types []sdk.ResourceType, actions ...string) sdk.Manifest {
		plugin := sdk.Manifest{
			ID: id, Name: name, Version: "1.0.0", Protocol: sdk.ProtocolVersion,
			Types: types, Actions: actions,
		}
		for _, kind := range types {
			if kind.Renderer != "" {
				plugin.Capabilities = append(plugin.Capabilities, sdk.Capability{ID: "preview", Action: "inspect", Types: []string{kind.ID}})
				plugin.Views = append(plugin.Views, sdk.UIContribution{
					ID: kind.ID, Label: kind.Label, Kind: "collection", TypeIDs: []string{kind.ID},
				})
			}
		}
		return plugin
	}
	comparison := func(plugin sdk.Manifest, types ...string) sdk.Manifest {
		plugin.Actions = append(plugin.Actions, sdk.ComparisonCapability)
		plugin.Capabilities = append(plugin.Capabilities, sdk.Capability{
			ID: sdk.ComparisonCapability, Action: sdk.ComparisonCapability, Types: types,
		})
		return plugin
	}
	thumbnailProvider := func(plugin sdk.Manifest, kindIDs ...string) sdk.Manifest {
		plugin.Actions = append(plugin.Actions, sdk.ThumbnailCapability)
		plugin.Capabilities = append(plugin.Capabilities, sdk.Capability{ID: sdk.ThumbnailCapability,
			Action: sdk.ThumbnailCapability, Types: kindIDs})
		return plugin
	}
	packages := []sdk.Manifest{
		comparison(module("class-diagrams", "Class Diagrams", []sdk.ResourceType{
			{ID: "class", Label: "Mermaid Class Diagram", Extensions: []string{".mmd", ".mermaid"}, Header: "class", Renderer: "mermaid", Icon: "resource-icons/class.svg"},
		}, "inspect"), "class"),
		module("mind-maps", "Mind Maps", []sdk.ResourceType{
			{ID: "mindmap", Label: "Mermaid Mind Map", Extensions: []string{".mmd", ".mermaid"}, Header: "mindmap", Renderer: "mermaid", Icon: "resource-icons/mindmap.svg"},
		}, "inspect"),
		explorerManifest(),
		comparison(module("artboards", "UI Preview", []sdk.ResourceType{
			{ID: "artboard", Label: "UI Preview", Extensions: []string{".uipreview"}, Renderer: "uipreview", Icon: "resource-icons/artboard.svg"},
			{ID: "svg", Label: "SVG", Extensions: []string{".svg"}, Renderer: "svg", Icon: "resource-icons/svg.svg"},
		}, "inspect"), "artboard"),
		thumbnailProvider(comparison(module("image-thumbnails", "Common Thumbnails", []sdk.ResourceType{
			{ID: "image", Label: "Image", Extensions: []string{".jpeg", ".jpg", ".png", ".gif", ".webp", ".bmp", ".tif", ".tiff"}, Renderer: "image", Icon: "resource-icons/image.svg"},
			{ID: "image.ico", Label: "ICO icon", Extensions: []string{".ico"}, Renderer: "image", Icon: "resource-icons/ico.svg"},
		}, "inspect"), "image", "image.ico"), "image", "image.ico"),
		thumbnailProvider(module("production-media", "Production Media", []sdk.ResourceType{
			{ID: "media.photoshop", Label: "Photoshop artwork", Extensions: []string{".psd"}, Icon: "resource-icons/media/artwork.svg"},
			{ID: "media.texture", Label: "Texture", Extensions: []string{".tga", ".dds"}, Icon: "resource-icons/media/texture.svg"},
			{ID: "media.hdr", Label: "HDR image", Extensions: []string{".exr", ".hdr"}, Icon: "resource-icons/media/hdr.svg"},
			{ID: "media.audio", Label: "Audio", Extensions: []string{".wav", ".aif", ".aiff", ".mp3", ".flac", ".ogg", ".opus", ".m4a", ".aac"}, Icon: "resource-icons/media/audio.svg"},
			{ID: "media.video", Label: "Video", Extensions: []string{".mp4", ".mov", ".webm", ".mkv", ".avi"}, Icon: "resource-icons/media/video.svg"},
		}), "media.photoshop", "media.texture", "media.hdr", "media.audio", "media.video"),
		module("unity", "Unity", unityBuiltinTypes(), "inspect"),
		module("dcc", "DCC File Types", []sdk.ResourceType{
			{ID: "blender", Label: "Blender Scene", Extensions: []string{".blend"}, Icon: "resource-icons/dcc/blender.svg"},
			{ID: "fbx", Label: "FBX Scene", Extensions: []string{".fbx"}, Icon: "resource-icons/dcc/fbx.svg"},
			{ID: "usd", Label: "USD Stage", Extensions: []string{".usd", ".usda", ".usdc", ".usdz"}, Icon: "resource-icons/dcc/usd.svg"},
		}, "inspect"),
	}
	for index := range packages {
		Configure(&packages[index])
	}
	return packages
}

func explorerManifest() sdk.Manifest {
	headless := false
	return sdk.Manifest{
		ID: sdk.FilesProviderID, Name: "Files", Version: "0.2.0", Protocol: sdk.ProtocolVersion,
		Scope: "Workspace", Stage: "Business", SharedWorkspaceRuntime: true, HeadlessSupport: &headless,
		SettingsSchemaID: "gasset.explorer.settings", SettingsSchemaVersion: 2,
		Views: []sdk.UIContribution{{ID: sdk.FilesViewID, Label: "Files", Kind: "files"}},
	}
}

func Configure(manifest *sdk.Manifest) {
	manifest.Locales = map[string]string{"en": "locales/en.json", "zh-Hans": "locales/zh-Hans.json"}
	var binding string
	switch manifest.ID {
	case sdk.FilesProviderID:
		manifest.Index, binding = 100, sdk.BindingFiles
		manifest.Views[0].Navigation = true
	case "artboards":
		manifest.Index, binding = 200, sdk.BindingArtboards
		manifest.Views[0].Navigation = true
	case "class-diagrams":
		manifest.Index, binding = 300, sdk.BindingClassDiagrams
		manifest.Views[0].Navigation = true
	case "mind-maps":
		manifest.Index, binding = 400, sdk.BindingMindMaps
		manifest.Views[0].Navigation = true
	case "git":
		manifest.Index, binding = 500, sdk.BindingVersionControl
		manifest.Views[0].Navigation = true
	case "image-thumbnails":
		manifest.Index = 600
	case "production-media":
		manifest.Index = 700
		manifest.Settings = []sdk.SettingsPage{{ID: "production-media", Label: "Production Media", Kind: "thumbnail-formats",
			Note: "The decoder is included in this package."}}
	case "dcc":
		manifest.Index = 800
	case "unity":
		manifest.Index, binding = 900, sdk.BindingUnity
		manifest.Settings = []sdk.SettingsPage{{ID: "unity", Label: "Unity projects", Kind: "unity"}}
	}
	if binding != "" {
		manifest.Bindings = []string{binding}
	}
}

func unityBuiltinTypes() []sdk.ResourceType {
	return []sdk.ResourceType{
		{ID: "unity-scene", Label: "Unity Scene", Extensions: []string{".unity"}, Icon: "resource-icons/unity/scene.svg"},
		{ID: "unity-prefab", Label: "Unity Prefab", Extensions: []string{".prefab"}, Icon: "resource-icons/unity/prefab.svg"},
		{ID: "unity-asset", Label: "Unity Asset", Extensions: []string{".asset"}, Icon: "resource-icons/unity/asset.svg"},
		{ID: "unity-meta", Label: "Unity Metadata", Extensions: []string{".meta"}, Icon: "resource-icons/unity/metadata.svg"},
		{ID: "unity-material", Label: "Unity Material", Extensions: []string{".mat"}, Icon: "resource-icons/unity/material.svg"},
		{ID: "unity-shader", Label: "Unity Shader", Extensions: []string{".shader"}, Icon: "resource-icons/unity/shader.svg"},
		{ID: "unity-shader-graph", Label: "Shader Graph", Extensions: []string{".shadergraph"}, Icon: "resource-icons/unity/shader-graph.svg"},
		{ID: "unity-shader-subgraph", Label: "Shader Subgraph", Extensions: []string{".shadersubgraph"}, Icon: "resource-icons/unity/shader-subgraph.svg"},
		{ID: "unity-animation", Label: "Unity Animation", Extensions: []string{".anim"}, Icon: "resource-icons/unity/animation.svg"},
		{ID: "unity-controller", Label: "Animator Controller", Extensions: []string{".controller"}, Icon: "resource-icons/unity/controller.svg"},
		{ID: "unity-override-controller", Label: "Override Controller", Extensions: []string{".overridecontroller"}, Icon: "resource-icons/unity/override-controller.svg"},
		{ID: "unity-sprite-atlas", Label: "Sprite Atlas", Extensions: []string{".spriteatlas"}, Icon: "resource-icons/unity/sprite-atlas.svg"},
		{ID: "unity-assembly", Label: "Assembly Definition", Extensions: []string{".asmdef"}, Icon: "resource-icons/unity/assembly.svg"},
		{ID: "unity-assembly-ref", Label: "Assembly Reference", Extensions: []string{".asmref"}, Icon: "resource-icons/unity/assembly-reference.svg"},
		{ID: "unity-package", Label: "Unity Package", Extensions: []string{".unitypackage"}, Icon: "resource-icons/unity/package.svg"},
	}
}
