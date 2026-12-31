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
