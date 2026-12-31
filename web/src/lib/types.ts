export interface AppConfig {
	has_api_key: boolean;
	refresh_minutes: number;
	shorts_max_seconds: number;
	backfill_enabled: boolean;
	backfill_pages_per_batch: number;
	backfill_delay_seconds: number;
	backfill_batch_pause_seconds: number;
	backfill_daily_quota: number;
}

export interface Channel {
	id: string;
	title: string;
	handle: string;
	thumbnail: string;
	uploads_playlist_id: string;
	group_name: string;
	added_at: string;
	last_synced_at: string;
	max_videos: number;
	backfill_status: string;
	backfill_next_page_token: string;
	backfill_fetched_count: number;
	backfill_total_count: number;
	backfill_last_run_at: string;
	video_count: number;
	unwatched_count: number;
}

export interface Playlist {
	id: string;
	title: string;
	channel_id: string;
	channel_title: string;
	thumbnail: string;
	group_name: string;
	added_at: string;
	last_synced_at: string;
	backfill_status: string;
	backfill_next_page_token: string;
	backfill_fetched_count: number;
	backfill_total_count: number;
	backfill_last_run_at: string;
	video_count: number;
	unwatched_count: number;
}

export interface VideoItem {
	id: string;
	channel_id: string;
	channel_title: string;
	channel_thumbnail?: string;
	title: string;
	thumbnail: string;
	published_at: string;
	duration_seconds: number;
	embeddable: number;
	live_status: string;
	is_short: number;
	watched: number;
	progress_seconds: number;
	in_watch_later: number;
	is_saved?: number;
	position?: number;
}

export interface VideoDetail extends VideoItem {
	description: string;
	channel_handle: string;
	is_saved: number;
}

export interface VideoPage {
	videos: VideoItem[];
	total: number;
	page: number;
	limit: number;
	has_more: boolean;
}

export interface VideoDetailResponse {
	video: VideoDetail;
	more_from_channel: VideoItem[];
	latest_from_my_channels: VideoItem[];
	playlist: Playlist | null;
	playlist_queue: VideoItem[];
}

export interface SavedSearch {
	id: string;
	name: string;
	query: string;
	filters: string;
	created_at: string;
}

export interface WatchStateResponse {
	video_id: string;
	watched: number;
	progress_seconds: number;
	updated_at: string;
}

export interface SyncStatus {
	is_syncing: boolean;
	last_synced_at: string;
	last_error: string;
	quota_exceeded: boolean;
	current_item: string;
	progress_message: string;
	has_api_key: boolean;
	refresh_minutes: number;
}

export interface BackfillStatus {
	enabled: boolean;
	status: string;
	is_running: boolean;
	is_paused: boolean;
	quota_exceeded: boolean;
	quota_used_today: number;
	quota_limit: number;
	current_item: string;
	progress_message: string;
	seconds_to_next_batch: number;
	summary: {
		total_items: number;
		done_items: number;
		pending_items: number;
		error_items: number;
	};
}

export interface Synonym {
	id: number;
	term: string;
	alias: string;
}

export interface SearchResult extends VideoItem {
	score: number;
	match_reason: string;
	match_reasons: string[];
	matched_tokens: string[];
	highlight_tokens: string[];
}

export interface SearchResponse {
	results: SearchResult[];
	total: number;
	page: number;
	limit: number;
	has_more: boolean;
	did_you_mean?: string;
	auto_corrected: boolean;
	corrected_query?: string;
	original_query?: string;
	ignored_tokens: string[];
	indexing_in_progress: boolean;
}

export interface SearchSuggestion {
	type: 'channel' | 'playlist' | 'history';
	id?: string;
	title: string;
	subtitle?: string;
	thumbnail?: string;
}

export interface SmartAddResponse {
	ambiguous?: boolean;
	type?: 'channel' | 'playlist' | 'video';
	video_id?: string;
	playlist_id?: string;
	message?: string;
	already_added?: boolean;
	error?: string;
}
