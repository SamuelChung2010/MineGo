package gui

import "github.com/egoist/mygo/ui"

// Minimal 16x16 monochrome SVG icons for navigation and account actions, parsed
// once at package initialization.
var (
	iconSwap = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="8" r="6.7"/><path d="M4.3 6.5 H11.4 L9.1 4.2 M11.7 9.5 H4.6 L6.9 11.8"/></svg>`,
	))
	iconPencil = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"><path d="M2 14 L3 10 L11.4 1.6 L14.4 4.6 L6 13 Z M9.4 3.6 L12.4 6.6 M3 10 L6 13"/></svg>`,
	))
	iconShirt = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"><path d="M5.5 2 C6.2 4.5 9.8 4.5 10.5 2 L14.8 4.3 L13.4 7.4 L11.6 6.6 V14 H4.4 V6.6 L2.6 7.4 L1.2 4.3 Z"/></svg>`,
	))
	iconBranch = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5"><circle cx="4" cy="3" r="1.75"/><circle cx="4" cy="13" r="1.75"/><circle cx="12" cy="4" r="1.75"/><path d="M4 4.75 V11.25 M12 5.75 C12 11 4 6 4 11.25"/></svg>`,
	))
	iconShield = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M8 1.5 L14 3.6 V7 C14 10.5 11 13.1 8 14.5 C5 13.1 2 10.5 2 7 V3.6 Z"/><path d="M5.2 7.5 L7.2 9.5 L11 5.7"/></svg>`,
	))
	iconUser = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"><circle cx="8" cy="5" r="3"/><path d="M2.6 14 C2.6 8.5 13.4 8.5 13.4 14"/></svg>`,
	))
	iconPlay = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><polygon points="4.5,2.5 13,8 4.5,13.5"/></svg>`,
	))
	iconLayers = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><polygon points="8,2 14,5.5 8,9 2,5.5"/><polyline points="2,8.5 8,12 14,8.5"/><polyline points="2,11.5 8,15 14,11.5"/></svg>`,
	))
	iconDownload = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><line x1="8" y1="2.5" x2="8" y2="10.5"/><polyline points="4.5,7.5 8,11 11.5,7.5"/><path d="M2.5,13.5 L13.5,13.5"/></svg>`,
	))
	iconSettings = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><line x1="2.5" y1="4.5" x2="13.5" y2="4.5"/><circle cx="5.5" cy="4.5" r="1.5" fill="currentColor"/><line x1="2.5" y1="8" x2="13.5" y2="8"/><circle cx="10.5" cy="8" r="1.5" fill="currentColor"/><line x1="2.5" y1="11.5" x2="13.5" y2="11.5"/><circle cx="6.5" cy="11.5" r="1.5" fill="currentColor"/></svg>`,
	))

	// Task #52: download navigation, install page, and default offline avatar icons.
	iconTasks = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><line x1="6" y1="4" x2="13.5" y2="4"/><line x1="6" y1="8" x2="13.5" y2="8"/><line x1="6" y1="12" x2="13.5" y2="12"/><polyline points="2.2,4 3.2,5 4.6,3.2"/><circle cx="3.2" cy="8" r="1" fill="currentColor"/><circle cx="3.2" cy="12" r="1" fill="currentColor"/></svg>`,
	))
	iconCube = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><polygon points="8,2 13.5,5 13.5,11 8,14 2.5,11 2.5,5"/><polyline points="2.5,5 8,8 13.5,5"/><line x1="8" y1="8" x2="8" y2="14"/></svg>`,
	))
	iconPuzzle = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"><path d="M6.2,2.5 C6.2,1.7 9.8,1.7 9.8,2.5 L9.8,4 L12.5,4 L12.5,6.8 C13.6,6.8 13.6,9.6 12.5,9.6 L12.5,12.5 L9.5,12.5 C9.5,11.4 6.5,11.4 6.5,12.5 L3.5,12.5 L3.5,9.6 C2.4,9.6 2.4,6.8 3.5,6.8 L3.5,4 L6.2,4 Z"/></svg>`,
	))
	iconPackage = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><polygon points="8,2 13.5,5 13.5,11 8,14 2.5,11 2.5,5"/><polyline points="2.5,5 8,8 13.5,5"/><line x1="8" y1="8" x2="8" y2="14"/><line x1="5.2" y1="3.5" x2="10.8" y2="6.5"/></svg>`,
	))
	iconGrid = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><rect x="2.5" y="2.5" width="4.5" height="4.5" rx="1"/><rect x="9" y="2.5" width="4.5" height="4.5" rx="1"/><rect x="2.5" y="9" width="4.5" height="4.5" rx="1"/><rect x="9" y="9" width="4.5" height="4.5" rx="1"/></svg>`,
	))
	iconImage = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><rect x="2" y="2.5" width="12" height="11" rx="1.5"/><circle cx="5.5" cy="6" r="1.1"/><polyline points="2.5,11.5 6.2,8.2 9,10.5 11.2,8.6 13.5,11"/></svg>`,
	))
	iconSun = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="8" r="2.8"/><line x1="8" y1="1.8" x2="8" y2="3.2"/><line x1="8" y1="12.8" x2="8" y2="14.2"/><line x1="1.8" y1="8" x2="3.2" y2="8"/><line x1="12.8" y1="8" x2="14.2" y2="8"/><line x1="3.6" y1="3.6" x2="4.6" y2="4.6"/><line x1="11.4" y1="11.4" x2="12.4" y2="12.4"/><line x1="12.4" y1="3.6" x2="11.4" y2="4.6"/><line x1="4.6" y1="11.4" x2="3.6" y2="12.4"/></svg>`,
	))
	iconArrowLeft = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><line x1="13" y1="8" x2="3.5" y2="8"/><polyline points="7.5,4 3.5,8 7.5,12"/></svg>`,
	))
	iconChevronRight = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><polyline points="6,3.5 10.5,8 6,12.5"/></svg>`,
	))
	iconChevronDown = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><polyline points="3.5,6 8,10.5 12.5,6"/></svg>`,
	))

	// Original colored isometric block SVGs for release and snapshot versions.
	iconBlockRelease = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><polygon points="16,3 28,9.5 16,16 4,9.5" fill="#5CB85C"/><polygon points="4,9.5 16,16 16,29 4,22.5" fill="#8B5E3C"/><polygon points="28,9.5 16,16 16,29 28,22.5" fill="#6E482C"/><polygon points="4,9.5 16,16 16,19.5 4,13" fill="#4CA64C"/><polygon points="28,9.5 16,16 16,19.5 28,13" fill="#3D8B3D"/></svg>`,
	))
	iconBlockSnapshot = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><polygon points="16,3 28,9.5 16,16 4,9.5" fill="#E6A23C"/><polygon points="4,9.5 16,16 16,29 4,22.5" fill="#7D8590"/><polygon points="28,9.5 16,16 16,29 28,22.5" fill="#5C636E"/><polygon points="4,9.5 16,16 16,19.5 4,13" fill="#CF8E2E"/><polygon points="28,9.5 16,16 16,19.5 28,13" fill="#B37620"/></svg>`,
	))

	// Original 8x8 blocky pixel-art default player avatar for offline accounts.
	iconDefaultAvatar = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8" shape-rendering="crispEdges"><rect width="8" height="8" fill="#D5A784"/><rect x="0" y="0" width="8" height="2" fill="#4A3321"/><rect x="0" y="2" width="1" height="1" fill="#4A3321"/><rect x="7" y="2" width="1" height="1" fill="#4A3321"/><rect x="1" y="4" width="1" height="1" fill="#FFFFFF"/><rect x="2" y="4" width="1" height="1" fill="#3B5BDB"/><rect x="5" y="4" width="1" height="1" fill="#3B5BDB"/><rect x="6" y="4" width="1" height="1" fill="#FFFFFF"/><rect x="3" y="5" width="2" height="1" fill="#B88664"/><rect x="2" y="6" width="4" height="1" fill="#7D4E35"/><rect x="2" y="7" width="1" height="1" fill="#7D4E35"/><rect x="5" y="7" width="1" height="1" fill="#7D4E35"/></svg>`,
	))

	// Task #53: external link icon for community project pages.
	iconExternalLink = ui.MustParseSVG([]byte(
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M9.5,2.5 L13.5,2.5 L13.5,6.5"/><line x1="7" y1="9" x2="13.5" y2="2.5"/><path d="M12,9.5 L12,13 L3,13 L3,4 L6.5,4"/></svg>`,
	))
)
