# Main Window Close and Quit

**Settings → Application preferences → General → When closing the main window** selects **Quit application** or **Minimize window**. The application keeps the choice in desktop settings. Minimizing retains the open workspaces and view state. The application quit command starts shutdown. [Settings](settings.md) · [Close artboard](../design/21-window-close.uipreview)

## Window and Session Lifecycle

MyGo sends close and quit events to the desktop. The palette editor prompts before discarding unsaved edits. Pending work receives cancellation when the app starts to quit. The desktop saves window and pane state and waits for owned workers before closing the host runtime. Workspace registrations, files, and operation history remain available after reopening. [Desktop lifecycle](../../../src/app/desktop/desktop.go) · [Runtime](architecture.md#automation-and-shutdown)

Check both close choices and application quit with isolated state. Verify restoring a minimized window, confirmation for a palette draft, and reopening the same workspace.
