async function loadBrowserFont() {
	const path = "fonts/NotoSansMonoCJKsc-Regular.otf";
	const response = await fetch(path);
	if (!response.ok) {
		throw new Error(`Could not load ${path} (HTTP ${response.status})`);
	}
	globalThis.pencodeBrowserFont = new Uint8Array(await response.arrayBuffer());
}
