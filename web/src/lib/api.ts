import type {
	AppConfig,
	Channel,
	Playlist,
	SavedSearch,
	VideoDetailResponse,
	VideoItem,
	VideoPage,
	WatchStateResponse
} from './types';

async function getJSON<T>(url: string): Promise<T> {
	const res = await fetch(url);
	if (!res.ok) {
		const body = await res.json().catch(() => ({ error: res.statusText }));
		throw new Error(body.error || `Request failed (${res.status})`);
	}
	return res.json() as Promise<T>;
}

export function fetchConfig(): Promise<AppConfig> {
	return getJSON<AppConfig>('/api/config');
}

export function fetchChannels(): Promise<{ channels: Channel[] }> {
	return getJSON('/api/channels');
}

export function fetchPlaylists(): Promise<{ playlists: Playlist[] }> {
	return getJSON('/api/playlists');
}

export function fetchSavedVideos(): Promise<{ saved_videos: VideoItem[] }> {
	return getJSON('/api/saved-videos');
}

export function fetchSavedSearches(): Promise<{ saved_searches: SavedSearch[] }> {
	return getJSON('/api/saved-searches');
}

export function fetchVideos(params: URLSearchParams): Promise<VideoPage> {
	return getJSON<VideoPage>(`/api/videos?${params.toString()}`);
}

export function fetchVideoDetail(videoId: string, playlistId?: string | null): Promise<VideoDetailResponse> {
	const qs = playlistId ? `?playlist=${encodeURIComponent(playlistId)}` : '';
	return getJSON<VideoDetailResponse>(`/api/videos/${encodeURIComponent(videoId)}${qs}`);
}

export async function updateWatchState(
	videoId: string,
	payload: { watched?: boolean; progress_seconds?: number }
): Promise<WatchStateResponse> {
	const res = await fetch(`/api/watch/${encodeURIComponent(videoId)}`, {
		method: 'POST',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(payload)
	});
	if (!res.ok) throw new Error('Failed to update watch state');
	return res.json() as Promise<WatchStateResponse>;
}

export async function setWatchLater(
	videoId: string,
	add: boolean
): Promise<{ success: boolean; in_watch_later: number; watch_later_count: number }> {
	const res = await fetch(`/api/watch-later/${encodeURIComponent(videoId)}`, {
		method: add ? 'POST' : 'DELETE'
	});
	if (!res.ok) throw new Error('Failed to update watch later');
	return res.json();
}
