# Tips & Tricks System

Javelin includes an interactive tips and tricks system designed to introduce developers to powerful keyboard shortcuts, Git workflows, review capabilities, and editor features without obstructing startup.

---

## Overview & Architecture

Unlike heavy IDEs that display large intrusive modals on startup, Javelin shows one small tip at a time, in a corner.

- **Non-Intrusive Floating Widget**: Appears gently in the bottom-right corner after an initial delay (~1.8 seconds), presenting one tip at a time with previous/next navigation and automatic progression.
- **Dedicated Tips Section in IDE**: An inspector tab labeled **Tips** (`#pane-right-tips`) displays all available tips in a searchable, filterable list directly alongside your code.
- **Left Bottom Bar Help Button**: The `#btn-help` button in the sidebar footer (`side-foot`) navigates directly to the Tips section in the inspector.
- **Built In**: Tips come from `web/src/tips-util.js` and need no network. Javelin also tries to load newer ones from its own site, but the page's security policy blocks that request, so only the built-in tips are shown.
- **Permanent Dismissal**: Users can permanently hide the floating tip popups at any time via the "Don't show tips" button, the inspector checkbox, or the `tips.enabled` preference in Settings (`Cmd/Ctrl+,`).

---

## How to Access Tips

1. **Floating Tip Widget**: Automatically appears shortly after opening Javelin unless permanently hidden. Use **‹** and **›** to browse tips one after another.
2. **Help Button**: Click the question mark icon in the left bottom bar (beside the theme and settings buttons) to open the Tips inspector panel.
3. **Inspector Tab**: Click the **Tips** tab in the right-side inspector header.
4. **Command Palette**: Press **`Cmd/Ctrl + Shift + P`** and choose **Help: Tips & Tricks (All Tips)** or **Help: Show Tip**.
5. **Keyboard Shortcuts Sheet**: Press **`?`** to open the keyboard cheat sheet, then click **💡 Tips & Tricks**.

---

## Keeping Tips Updated (Agent & Contributor Guidelines)

> [!IMPORTANT]
> Whenever rolling out a new user-facing feature, shortcut, command, or workflow improvement, add a corresponding tip entry so users can discover it.

### Tip Entry Schema

Each tip is a JSON object with the following fields:

```json
{
  "id": "feature-slug",
  "title": "Clear and Concise Title",
  "category": "Navigation | Git | AI | Editing | Viewer | Workbench | Performance",
  "tag": "ShortTag",
  "content": "Short markdown description of the feature. Supports **bold**, `code`, links, and <kbd> tags.",
  "shortcut": "Mod+Key" // optional keyboard shortcut combo
}
```

### Steps to Add or Update a Tip

1. Add the entry to `DEFAULT_TIPS` in `web/src/tips-util.js`.
2. Run `make web` to rebuild the page scripts.
3. Run `node --test web/src/tips.test.js`. The test for `../web/public/tips.json` fails here, because that file belongs to px0's website.
4. Run `make build`.
