export function formatDuration(seconds: number): string {
	if (!seconds || seconds <= 0) return '';
	const h = Math.floor(seconds / 3600);
	const m = Math.floor((seconds % 3600) / 60);
	const s = Math.floor(seconds % 60);
	if (h > 0) {
		return `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
	}
	return `${m}:${String(s).padStart(2, '0')}`;
}

export function formatRelativeTime(dateString: string): string {
	if (!dateString) return '';
	const date = new Date(dateString);
	if (Number.isNaN(date.getTime())) return '';
	const diffSec = Math.floor((Date.now() - date.getTime()) / 1000);
	if (diffSec < 60) return 'Just now';
	const diffMin = Math.floor(diffSec / 60);
	if (diffMin < 60) return `${diffMin}m ago`;
	const diffHours = Math.floor(diffMin / 60);
	if (diffHours < 24) return `${diffHours}h ago`;
	const diffDays = Math.floor(diffHours / 24);
	if (diffDays < 7) return `${diffDays}d ago`;
	const diffWeeks = Math.floor(diffDays / 7);
	if (diffWeeks < 4) return `${diffWeeks}w ago`;
	const diffMonths = Math.floor(diffDays / 30);
	if (diffMonths < 12) return `${diffMonths}mo ago`;
	const diffYears = Math.floor(diffDays / 365);
	return `${diffYears}y ago`;
}

export interface TextPart {
	text: string;
	href?: string;
}

export function splitAutolinks(text: string): TextPart[] {
	if (!text) return [];
	const parts: TextPart[] = [];
	const urlRegex = /(https?:\/\/[^\s<>]+)/g;
	let lastIndex = 0;
	for (const match of text.matchAll(urlRegex)) {
		const idx = match.index ?? 0;
		if (idx > lastIndex) {
			parts.push({ text: text.slice(lastIndex, idx) });
		}
		const url = match[0];
		parts.push({ text: url, href: url });
		lastIndex = idx + url.length;
	}
	if (lastIndex < text.length) {
		parts.push({ text: text.slice(lastIndex) });
	}
	return parts;
}

export interface HighlightPart {
	text: string;
	match: boolean;
}

export function splitHighlights(text: string, tokens?: string[]): HighlightPart[] {
	if (!text) return [];
	const clean = (tokens ?? []).map((t) => t.trim()).filter((t) => t.length >= 2);
	if (clean.length === 0) return [{ text, match: false }];

	const escaped = clean.map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'));
	const re = new RegExp(`(${escaped.join('|')})`, 'gi');
	const lowSet = new Set(clean.map((t) => t.toLowerCase()));

	const parts: HighlightPart[] = [];
	let last = 0;
	for (const m of text.matchAll(re)) {
		const idx = m.index ?? 0;
		if (idx > last) {
			parts.push({ text: text.slice(last, idx), match: false });
		}
		const seg = m[0];
		parts.push({ text: seg, match: lowSet.has(seg.toLowerCase()) });
		last = idx + seg.length;
	}
	if (last < text.length) {
		parts.push({ text: text.slice(last), match: false });
	}
	return parts;
}
