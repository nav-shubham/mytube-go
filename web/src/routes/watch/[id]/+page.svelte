<script lang="ts">
	import { onDestroy } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { fetchVideoDetail, setWatchLater, updateWatchState } from '$lib/api';
	import { formatDuration, splitAutolinks } from '$lib/format';
	import type { Playlist, VideoDetail, VideoItem } from '$lib/types';

	let video = $state<VideoDetail | null>(null);
	let playlist = $state<Playlist | null>(null);
	let playlistQueue = $state<VideoItem[]>([]);
	let moreFromChannel = $state<VideoItem[]>([]);
	let latestOther = $state<VideoItem[]>([]);
	let loading = $state(true);
	let errorMsg = $state('');
	let descExpanded = $state(false);
	let showEndScreen = $state(false);
	let autoAdvance = $state(true);

	let player: YTPlayer | null = null;
	let progressTimer: ReturnType<typeof setInterval> | null = null;
	let hasAutoMarkedWatched = false;

	const videoId = $derived(page.params.id ?? '');
	const playlistId = $derived(page.url.searchParams.get('playlist') || page.url.searchParams.get('list'));

	const currentQueueIndex = $derived.by(() => {
		if (!playlistQueue.length) return -1;
		const idx = playlistQueue.findIndex((item) => item.id === videoId);
		return idx >= 0 ? idx : 0;
	});

	const nextQueueVideo = $derived(
		playlist && currentQueueIndex >= 0 && currentQueueIndex < playlistQueue.length - 1
			? playlistQueue[currentQueueIndex + 1]
			: null
	);

	const prevQueueVideo = $derived(
		playlist && currentQueueIndex > 0 ? playlistQueue[currentQueueIndex - 1] : null
	);

	const endScreenSuggestions = $derived.by(() => {
		const list: VideoItem[] = [];
		if (nextQueueVideo) list.push(nextQueueVideo);
		for (const item of moreFromChannel) {
			if (list.length >= 4) break;
			if (!list.some((x) => x.id === item.id)) list.push(item);
		}
		for (const item of latestOther) {
			if (list.length >= 4) break;
			if (!list.some((x) => x.id === item.id)) list.push(item);
		}
		return list;
	});

	const descParts = $derived(splitAutolinks(video?.description || ''));

	function queueHref(id: string): string {
		return playlist ? `/watch/${id}?playlist=${encodeURIComponent(playlist.id)}` : `/watch/${id}`;
	}

	function stopProgressTimer() {
		if (progressTimer) {
			clearInterval(progressTimer);
			progressTimer = null;
		}
	}

	function destroyPlayer() {
		stopProgressTimer();
		if (player) {
			try {
				player.destroy();
			} catch {
				// ignore
			}
			player = null;
		}
	}

	async function saveProgress(seconds: number, markWatched = false) {
		if (!video) return;
		try {
			const payload: { progress_seconds: number; watched?: boolean } = {
				progress_seconds: Math.max(0, Math.floor(seconds))
			};
			if (markWatched) payload.watched = true;
			const res = await updateWatchState(video.id, payload);
			if (video) {
				video.progress_seconds = res.progress_seconds;
				video.watched = res.watched;
			}
		} catch (err) {
			console.error('save progress failed:', err);
		}
	}

	function checkAndSavePlayback() {
		if (!player || typeof player.getCurrentTime !== 'function') return;
		const current = player.getCurrentTime();
		const total = player.getDuration();
		if (total > 0 && current / total >= 0.9 && !hasAutoMarkedWatched) {
			hasAutoMarkedWatched = true;
			saveProgress(current, true);
		} else {
			saveProgress(current, false);
		}
	}

	function ensureYouTubeAPI(): Promise<void> {
		if (window.YT?.Player) return Promise.resolve();
		return new Promise((resolve) => {
			const existing = window.onYouTubeIframeAPIReady;
			window.onYouTubeIframeAPIReady = () => {
				if (existing) existing();
				resolve();
			};
			if (!document.querySelector('script[src="https://www.youtube.com/iframe_api"]')) {
				const tag = document.createElement('script');
				tag.src = 'https://www.youtube.com/iframe_api';
				document.head.appendChild(tag);
			}
		});
	}

	async function initPlayer(v: VideoDetail) {
		destroyPlayer();
		showEndScreen = false;
		hasAutoMarkedWatched = v.watched === 1;
		if (!v.embeddable) return;

		await ensureYouTubeAPI();
		if (!window.YT?.Player || videoId !== v.id) return;

		const startSeconds = v.progress_seconds > 5 && v.watched !== 1 ? Math.floor(v.progress_seconds) : 0;
		player = new window.YT.Player('youtubePlayer', {
			videoId: v.id,
			playerVars: {
				autoplay: 1,
				rel: 0,
				modestbranding: 1,
				start: startSeconds,
				playsinline: 1
			},
			events: {
				onStateChange: (event) => {
					const PS = window.YT?.PlayerState;
					if (!PS) return;
					if (event.data === PS.PLAYING) {
						showEndScreen = false;
						if (!progressTimer) {
							progressTimer = setInterval(checkAndSavePlayback, 5000);
						}
					} else {
						stopProgressTimer();
						if (event.data === PS.PAUSED) {
							checkAndSavePlayback();
						} else if (event.data === PS.ENDED) {
							const dur = player?.getDuration() || v.duration_seconds || 0;
							saveProgress(dur, true);
							showEndScreen = true;
							if (autoAdvance && nextQueueVideo) {
								const nextHref = queueHref(nextQueueVideo.id);
								setTimeout(() => {
									if (showEndScreen) goto(nextHref);
								}, 2500);
							}
						}
					}
				}
			}
		});
	}

	function replayVideo() {
		showEndScreen = false;
		if (player) {
			player.seekTo(0, true);
			player.playVideo();
		}
	}

	async function toggleWatched() {
		if (!video) return;
		const next = video.watched !== 1;
		try {
			const res = await updateWatchState(video.id, { watched: next });
			video.watched = res.watched;
		} catch (err) {
			console.error(err);
		}
	}

	async function toggleWatchLater() {
		if (!video) return;
		const next = video.in_watch_later !== 1;
		try {
			const res = await setWatchLater(video.id, next);
			video.in_watch_later = res.in_watch_later;
		} catch (err) {
			console.error(err);
		}
	}

	async function loadVideo(id: string, plId: string | null) {
		loading = true;
		errorMsg = '';
		descExpanded = false;
		showEndScreen = false;
		try {
			const res = await fetchVideoDetail(id, plId);
			video = res.video;
			playlist = res.playlist;
			playlistQueue = res.playlist_queue;
			moreFromChannel = res.more_from_channel;
			latestOther = res.latest_from_my_channels;
			queueMicrotask(() => {
				if (video) initPlayer(video);
			});
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to load video';
			video = null;
		} finally {
			loading = false;
		}
	}

	$effect(() => {
		const id = videoId;
		const pl = playlistId;
		if (id) {
			loadVideo(id, pl);
		}
	});

	onDestroy(() => {
		destroyPlayer();
	});
</script>

<svelte:head>
	<title>{video ? `${video.title} — MyTube` : 'Watch — MyTube'}</title>
</svelte:head>

{#if loading && !video}
	<div class="empty-state">Loading video...</div>
{:else if errorMsg}
	<div class="empty-state">
		<h3>{errorMsg}</h3>
		<p style="margin-top: 10px;"><a href="/" class="btn-pill">← Back to Feed</a></p>
	</div>
{:else if video}
	<div class="watch-container">
		<div class="player-section">
			<div class="video-player-frame">
				{#if video.embeddable}
					<div id="youtubePlayer"></div>
					{#if showEndScreen}
						<div class="end-screen-overlay">
							<div class="end-screen-header">
								<div>
									<div style="font-size: 0.72rem; text-transform: uppercase; color: var(--text-secondary); letter-spacing: 0.06em;">
										Up next from your library
									</div>
									<h3 style="font-size: 1.05rem;">Video finished</h3>
								</div>
								<div style="display: flex; gap: 8px;">
									<button class="btn-pill" onclick={replayVideo}>Replay</button>
									<button class="btn-pill" onclick={() => (showEndScreen = false)}>Dismiss</button>
								</div>
							</div>
							<div class="end-screen-grid">
								{#each endScreenSuggestions as item (item.id)}
									<a href={queueHref(item.id)} class="end-screen-card">
										<img src={item.thumbnail || '/placeholder.svg'} alt={item.title} referrerpolicy="no-referrer" />
										<div class="end-screen-card-title">{item.title}</div>
										<div style="font-size: 0.72rem; color: var(--text-secondary);">{item.channel_title}</div>
									</a>
								{/each}
							</div>
						</div>
					{/if}
				{:else}
					<div class="non-embeddable-banner">
						<h2 style="font-size: 1.2rem; margin-bottom: 8px;">Embedding disabled for this video</h2>
						<p style="color: #aaa; max-width: 460px; margin-bottom: 18px;">
							The creator disabled third-party embedded playback. You can watch it directly on YouTube.
						</p>
						<a
							href="https://www.youtube.com/watch?v={video.id}"
							target="_blank"
							rel="noopener noreferrer"
							class="btn-pill btn-primary"
						>
							Open on YouTube &nearr;
						</a>
					</div>
				{/if}
			</div>

			<h1 class="watch-title">{video.title}</h1>

			<div class="watch-actions-bar">
				<div class="watch-channel-info">
					<a href="/?channel={encodeURIComponent(video.channel_id)}">
						{#if video.channel_thumbnail}
							<img class="watch-channel-avatar" src={video.channel_thumbnail} alt={video.channel_title} referrerpolicy="no-referrer" />
						{:else}
							<div class="watch-channel-avatar">{(video.channel_title || 'Y')[0]}</div>
						{/if}
					</a>
					<div>
						<a href="/?channel={encodeURIComponent(video.channel_id)}" class="watch-channel-name">
							{video.channel_title}
						</a>
						<div class="watch-channel-sub">
							{#if video.channel_handle}{video.channel_handle} &bull; {/if}
							{#if video.published_at}{new Date(video.published_at).toLocaleDateString()}{/if}
						</div>
					</div>
				</div>

				<div class="watch-buttons">
					<button
						class={['btn-pill', { 'btn-primary': video.in_watch_later === 1 }]}
						onclick={toggleWatchLater}
					>
						{video.in_watch_later === 1 ? 'Saved to Queue' : 'Watch Later'}
					</button>
					<button
						class={['btn-pill', { 'btn-primary': video.watched === 1 }]}
						onclick={toggleWatched}
					>
						{video.watched === 1 ? 'Watched ✓' : 'Mark Watched'}
					</button>
					<a
						href="https://www.youtube.com/watch?v={video.id}"
						target="_blank"
						rel="noopener noreferrer"
						class="btn-pill"
					>
						YouTube &nearr;
					</a>
				</div>
			</div>

			<div class="watch-description-box">
				<div class="description-header">
					{#if video.published_at}
						Published on {new Date(video.published_at).toLocaleDateString(undefined, {
							weekday: 'long',
							year: 'numeric',
							month: 'long',
							day: 'numeric'
						})}
					{/if}
				</div>
				<div class={['description-content', { collapsed: !descExpanded && (video.description?.length ?? 0) > 260 }]}>
					{#if video.description}
						{#each descParts as part, i (i)}
							{#if part.href}
								<a
									href={part.href}
									target="_blank"
									rel="noopener noreferrer"
									style="color: var(--accent-blue); text-decoration: underline;"
								>{part.text}</a>
							{:else}{part.text}{/if}
						{/each}
					{:else}
						No description provided.
					{/if}
				</div>
				{#if (video.description?.length ?? 0) > 260}
					<button class="description-toggle" onclick={() => (descExpanded = !descExpanded)}>
						{descExpanded ? 'Show less' : 'Show more'}
					</button>
				{/if}
			</div>
		</div>

		<aside>
			{#if playlist && playlistQueue.length > 0}
				<div class="playlist-queue-card">
					<div class="playlist-queue-header">
						<div style="flex: 1; min-width: 0;">
							<div style="font-size: 0.7rem; text-transform: uppercase; color: var(--text-muted); font-weight: 700;">
								Playlist Queue
							</div>
							<div style="font-size: 0.94rem; font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap;">
								{playlist.title}
							</div>
							<div style="font-size: 0.78rem; color: var(--text-secondary);">
								Video {currentQueueIndex + 1} of {playlistQueue.length}
								&bull;
								<label style="cursor: pointer;">
									<input type="checkbox" bind:checked={autoAdvance} style="vertical-align: middle;" />
									Auto-next
								</label>
							</div>
						</div>
						<div style="display: flex; gap: 2px;">
							<button
								class="btn-icon"
								disabled={!prevQueueVideo}
								title="Previous video"
								onclick={() => prevQueueVideo && goto(queueHref(prevQueueVideo.id))}
							>
								<svg viewBox="0 0 24 24"><path d="M6 6h2v12H6zm3.5 6l8.5 6V6z" /></svg>
							</button>
							<button
								class="btn-icon"
								disabled={!nextQueueVideo}
								title="Next video"
								onclick={() => nextQueueVideo && goto(queueHref(nextQueueVideo.id))}
							>
								<svg viewBox="0 0 24 24"><path d="M6 18l8.5-6L6 6v12zM16 6v12h2V6h-2z" /></svg>
							</button>
						</div>
					</div>
					<div class="playlist-queue-list">
						{#each playlistQueue as item, idx (item.id)}
							<a
								href={queueHref(item.id)}
								class={['queue-item', { active: idx === currentQueueIndex }]}
							>
								<span class="queue-item-index">{idx + 1}</span>
								<div class="mini-thumb-wrapper" style="width: 84px;">
									<img class="mini-thumb" src={item.thumbnail || '/placeholder.svg'} alt="" loading="lazy" referrerpolicy="no-referrer" />
									{#if item.duration_seconds > 0}
										<span class="duration-badge" style="font-size: 0.64rem; padding: 1px 3px;">
											{formatDuration(item.duration_seconds)}
										</span>
									{/if}
								</div>
								<div class="mini-meta">
									<div class="mini-title">{item.title}</div>
									<div class="mini-channel">{item.channel_title}</div>
								</div>
							</a>
						{/each}
					</div>
				</div>
			{/if}

			<div class="rec-section">
				<h3 class="rec-section-title">More from {video.channel_title}</h3>
				{#if moreFromChannel.length === 0}
					<p style="color: var(--text-muted); font-size: 0.84rem;">No other videos from this channel.</p>
				{:else}
					{#each moreFromChannel as item (item.id)}
						<a href="/watch/{item.id}" class="mini-video-card">
							<div class="mini-thumb-wrapper">
								<img class="mini-thumb" src={item.thumbnail || '/placeholder.svg'} alt={item.title} loading="lazy" referrerpolicy="no-referrer" />
								{#if item.duration_seconds > 0}
									<div class="duration-badge" style="font-size: 0.64rem; padding: 1px 4px;">
										{formatDuration(item.duration_seconds)}
									</div>
								{/if}
							</div>
							<div class="mini-meta">
								<div class="mini-title">{item.title}</div>
								<div class="mini-channel">{item.channel_title}</div>
								{#if item.watched === 1}
									<div style="font-size: 0.72rem; color: var(--accent-green);">&#10003; Watched</div>
								{/if}
							</div>
						</a>
					{/each}
				{/if}
			</div>

			<div class="rec-section">
				<h3 class="rec-section-title">Latest from your channels</h3>
				{#if latestOther.length === 0}
					<p style="color: var(--text-muted); font-size: 0.84rem;">No other videos from your channels.</p>
				{:else}
					{#each latestOther as item (item.id)}
						<a href="/watch/{item.id}" class="mini-video-card">
							<div class="mini-thumb-wrapper">
								<img class="mini-thumb" src={item.thumbnail || '/placeholder.svg'} alt={item.title} loading="lazy" referrerpolicy="no-referrer" />
								{#if item.duration_seconds > 0}
									<div class="duration-badge" style="font-size: 0.64rem; padding: 1px 4px;">
										{formatDuration(item.duration_seconds)}
									</div>
								{/if}
							</div>
							<div class="mini-meta">
								<div class="mini-title">{item.title}</div>
								<div class="mini-channel">{item.channel_title}</div>
								{#if item.watched === 1}
									<div style="font-size: 0.72rem; color: var(--accent-green);">&#10003; Watched</div>
								{/if}
							</div>
						</a>
					{/each}
				{/if}
			</div>
		</aside>
	</div>
{/if}
