# Unity File Types

The `unity` provider registers Unity file types and checks Unity project context for ambiguous extensions. A project has an `Assets` folder and `ProjectSettings/ProjectVersion.txt`. Within valid mounts, project discovery can apply the configured ignore defaults and record that application by workspace. [Type definitions](../../../../src/framework/plugins/unity_types.go) · [Project service](../../../../src/framework/plugins/unity_projects.go)

Unity registers distinct color artwork for each of its resource types. A Prefab uses a blue cube and its metadata uses a document with a green tag. Shader, Shader Graph, and Shader Subgraph have different silhouettes within the same color family. [Unity artwork](../../../../src/framework/plugins/resource-icons/unity) · [Resource icon contract](../icons.md#resource-type-icons)

## Plugin Settings

Open **Settings → Plugins → Unity projects** to configure project detection, automatic ignore defaults, and the default patterns. Detected projects appear in the project list. A verified project can receive missing defaults on request. The shared file service keeps other saved ignore rules. [Settings](../../../../src/framework/plugins/unity_settings.go) · [Ignore policy](../filesystem.md#ignore-rules)

Workspace MCP exposes `gasset.types.unity.list_projects` and a writable action to apply defaults. Administration exposes the Unity settings and revision-checked updates. Use discovery for the current parameter schema. [Project tools](../../../../src/plugins/builtin/unityproject/tools.go) · [Settings tools](../../../../src/framework/automation/unity_settings.go)
