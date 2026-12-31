import type {
	AppConfig,
	BackfillStatus,
	Channel,
	Playlist,
	SavedSearch,
	SearchResponse,
	SearchSuggestion,
	SmartAddResponse,
	Synonym,
	SyncStatus,
	VideoDetailResponse,
	VideoItem,
	VideoPage,
	WatchStateResponse
} from './types';

async function requestJSON<T>(url: string, init?: RequestInit): Promise<T> {
	const res = await fetch(url, init);
	const data = await res.json().catch(() => ({ error: res.statusText }));
	if (!res.ok) {
		throw new Error(data.error || data.message || `Request failed (${res.status})`);
	}
	return data as T;
}

function jsonInit(method: string, body?: unknown): RequestInit {
	return {
		method,
		headers: { 'Content-Type': 'application/json' },
		body: body === undefined ? undefined : JSON.stringify(body)
	};
}

export const fetchConfig = (): Promise<AppConfig> => requestJSON('/api/config');
export const fetchChannels = (): Promise<{ channels: Channel[] }> => requestJSON('/api/channels');
export const fetchPlaylists = (): Promise<{ playlists: Playlist[] }> => requestJSON('/api/playlists');
export const fetchSavedVideos = (): Promise<{ saved_videos: VideoItem[] }> => requestJSON('/api/saved-videos');
export const fetchSavedSearches = (): Promise<{ saved_searches: SavedSearch[] }> => requestJSON('/api/saved-searches');
export const fetchVideos = (params: URLSearchParams): Promise<VideoPage> =>
	requestJSON(`/api/videos?${params.toString()}`);

export function fetchVideoDetail(videoId: string, playlistId?: string | null): Promise<VideoDetailResponse> {
	const qs = playlistId ? `?playlist=${encodeURIComponent(playlistId)}` : '';
	return requestJSON(`/api/videos/${encodeURIComponent(videoId)}${qs}`);
}

export const updateWatchState = (
	videoId: string,
	payload: { watched?: boolean; progress_seconds?: number }
): Promise<WatchStateResponse> => requestJSON(`/api/watch/${encodeURIComponent(videoId)}`, jsonInit('POST', payload));

export const setWatchLater = (
	videoId: string,
	add: boolean
): Promise<{ success: boolean; in_watch_later: number; watch_later_count: number }> =>
	requestJSON(`/api/watch-later/${encodeURIComponent(videoId)}`, { method: add ? 'POST' : 'DELETE' });

// Phase 1B: Smart Paste, Manage, Sync & Backfill
export const smartAdd = (input: string, groupName = '', targetType?: string): Promise<SmartAddResponse> =>
	requestJSON('/api/add', jsonInit('POST', { input, group_name: groupName, target_type: targetType }));

export const updateChannel = (id: string, groupName: string) =>
	requestJSON(`/api/channels/${encodeURIComponent(id)}`, jsonInit('PATCH', { group_name: groupName }));

export const deleteChannel = (id: string) =>
	requestJSON(`/api/channels/${encodeURIComponent(id)}`, { method: 'DELETE' });

export const updatePlaylist = (id: string, groupName: string) =>
	requestJSON(`/api/playlists/${encodeURIComponent(id)}`, jsonInit('PATCH', { group_name: groupName }));

export const deletePlaylist = (id: string) =>
	requestJSON(`/api/playlists/${encodeURIComponent(id)}`, { method: 'DELETE' });

export const deleteSavedVideo = (id: string) =>
	requestJSON(`/api/saved-videos/${encodeURIComponent(id)}`, { method: 'DELETE' });

export const triggerSyncAll = () => requestJSON<{ success: boolean; message: string }>('/api/sync', { method: 'POST' });

export const triggerSyncChannel = (id: string) =>
	requestJSON<{ success: boolean; message: string }>(`/api/sync/${encodeURIComponent(id)}`, { method: 'POST' });

export const triggerSyncPlaylist = (id: string, full = true) =>
	requestJSON<{ success: boolean; message: string }>(
		`/api/playlists/${encodeURIComponent(id)}/sync?full=${full ? '1' : '0'}`,
		{ method: 'POST' }
	);

export const fetchSyncStatus = (): Promise<SyncStatus> => requestJSON('/api/sync/status');
export const fetchBackfillStatus = (): Promise<BackfillStatus> => requestJSON('/api/backfill/status');
export const pauseBackfill = () => requestJSON('/api/backfill/pause', { method: 'POST' });
export const resumeBackfill = () => requestJSON('/api/backfill/resume', { method: 'POST' });

export const prioritizeChannelBackfill = (id: string) =>
	requestJSON(`/api/channels/${encodeURIComponent(id)}/backfill`, { method: 'POST' });

export const prioritizePlaylistBackfill = (id: string) =>
	requestJSON(`/api/playlists/${encodeURIComponent(id)}/backfill`, { method: 'POST' });

// Phase 1C: Search, Synonyms & Saved Searches
export const searchLibrary = (q: string, sort: string, page: number, limit = 24): Promise<SearchResponse> => {
	const params = new URLSearchParams({ q, sort, page: String(page), limit: String(limit) });
	return requestJSON(`/api/search?${params.toString()}`);
};

export const fetchSuggestions = (q: string): Promise<{ suggestions: SearchSuggestion[] }> =>
	requestJSON(`/api/search/suggest?q=${encodeURIComponent(q)}`);

export const fetchSynonyms = (): Promise<{ synonyms: Synonym[] }> => requestJSON('/api/synonyms');

export const addSynonym = (term: string, alias: string): Promise<{ success: boolean; synonym: Synonym }> =>
	requestJSON('/api/synonyms', jsonInit('POST', { term, alias }));

export const deleteSynonym = (id: number) =>
	requestJSON(`/api/synonyms/${id}`, { method: 'DELETE' });

export const addSavedSearch = (name: string, query: string): Promise<{ success: boolean; saved_search: SavedSearch }> =>
	requestJSON('/api/saved-searches', jsonInit('POST', { name, query }));

export const deleteSavedSearch = (id: string) =>
	requestJSON(`/api/saved-searches/${encodeURIComponent(id)}`, { method: 'DELETE' });
