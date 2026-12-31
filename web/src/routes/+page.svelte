<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import {
		addSavedSearch,
		deleteSavedSearch,
		fetchChannels,
		fetchPlaylists,
		fetchSavedSearches,
		fetchSavedVideos,
		fetchVideos,
		searchLibrary,
		setWatchLater,
		updateWatchState
	} from '$lib/api';
	import { formatDuration, formatRelativeTime, splitHighlights } from '$lib/format';
	import type { Channel, Playlist, SavedSearch, SearchResult, VideoItem } from '$lib/types';

	let channels = $state<Channel[]>([]);
	let playlists = $state<Playlist[]>([]);
	let savedSearches = $state<SavedSearch[]>([]);
	let savedCount = $state(0);
	let watchLaterCount = $state(0);

	let videos = $state<(VideoItem | SearchResult)[]>([]);
	let total = $state(0);
	let currentPage = $state(1);
	let hasMore = $state(false);
	let loading = $state(false);
	let errorMsg = $state('');

	let source = $state<'all' | 'channels' | 'playlists' | 'saved'>('all');
	let channelId = $state<string | null>(null);
	let playlistId = $state<string | null>(null);
	let groupName = $state<string | null>(null);
	let watchLaterOnly = $state(false);
	let unwatchedOnly = $state(false);
	let includeShorts = $state(false);
	let dateRange = $state<'all' | 'today' | 'week' | 'month'>('all');
	let playlistSort = $state<'playlist' | 'newest'>('playlist');

	// Smart search state
	let searchQuery = $state('');
	let searchSort = $state<'relevance' | 'newest' | 'oldest' | 'longest'>('relevance');
	let didYouMean = $state('');
	let autoCorrected = $state(false);
	let correctedQuery = $state('');
	let originalQuery = $state('');
	let ignoredTokens = $state<string[]>([]);
	let indexingInProgress = $state(false);

	let showPlaylists = $state(true);
	let showChannels = $state(true);
	let sidebarOpen = $state(false);

	const groupedChannels = $derived.by(() => {
		const map = new Map<string, Channel[]>();
		for (const ch of channels) {
			const g = ch.group_name || 'General';
			const list = map.get(g) ?? [];
			list.push(ch);
			map.set(g, list);
		}
		return Array.from(map.entries()).sort(([a], [b]) => a.localeCompare(b));
	});

	const activeHeading = $derived.by(() => {
		if (searchQuery) return '';
		if (watchLaterOnly) return 'Watch Later';
		if (source === 'saved') return 'Saved Videos';
		if (playlistId) {
			const pl = playlists.find((p) => p.id === playlistId);
			return `Playlist: ${pl?.title ?? playlistId}`;
		}
		if (channelId) {
			const ch = channels.find((c) => c.id === channelId);
			return `Channel: ${ch?.title ?? channelId}`;
		}
		if (groupName) return `Group: ${groupName}`;
		if (source !== 'all') return `Source: ${source[0].toUpperCase()}${source.slice(1)}`;
		return '';
	});

	function buildParams(nextPage: number): URLSearchParams {
		const params = new URLSearchParams({
			page: String(nextPage),
			limit: '24',
			source,
			shorts: includeShorts ? '1' : '0',
			unwatched: unwatchedOnly ? '1' : '0',
			range: dateRange
		});
		if (channelId) params.set('channel', channelId);
		if (playlistId) {
			params.set('playlist', playlistId);
			params.set('sort', playlistSort);
		}
		if (groupName) params.set('group', groupName);
		if (source === 'saved') params.set('saved', '1');
		if (watchLaterOnly) params.set('watch_later', '1');
		return params;
	}

	async function loadVideos(reset: boolean) {
		if (loading) return;
		loading = true;
		errorMsg = '';
		const nextPage = reset ? 1 : currentPage + 1;
		try {
			if (searchQuery.trim()) {
				const res = await searchLibrary(searchQuery.trim(), searchSort, nextPage, 24);
				videos = reset ? res.results : [...videos, ...res.results];
				total = res.total;
				currentPage = res.page;
				hasMore = res.has_more;
				didYouMean = res.did_you_mean ?? '';
				autoCorrected = res.auto_corrected;
				correctedQuery = res.corrected_query ?? '';
				originalQuery = res.original_query ?? '';
				ignoredTokens = res.ignored_tokens ?? [];
				indexingInProgress = res.indexing_in_progress;
			} else {
				const res = await fetchVideos(buildParams(nextPage));
				videos = reset ? res.videos : [...videos, ...res.videos];
				total = res.total;
				currentPage = res.page;
				hasMore = res.has_more;
				didYouMean = '';
				autoCorrected = false;
				ignoredTokens = [];
				indexingInProgress = false;
				if (watchLaterOnly) {
					watchLaterCount = res.total;
				}
			}
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to load videos';
		} finally {
			loading = false;
		}
	}

	async function loadSidebar() {
		try {
			const [chRes, plRes, svRes, ssRes, wlRes] = await Promise.all([
				fetchChannels(),
				fetchPlaylists(),
				fetchSavedVideos(),
				fetchSavedSearches(),
				fetchVideos(new URLSearchParams({ watch_later: '1', limit: '1', page: '1' }))
			]);
			channels = chRes.channels;
			playlists = plRes.playlists;
			savedCount = svRes.saved_videos.length;
			savedSearches = ssRes.saved_searches;
			watchLaterCount = wlRes.total;
		} catch (err) {
			console.error('Sidebar load error:', err);
		}
	}

	function clearFiltersAndSearch() {
		searchQuery = '';
		channelId = null;
		playlistId = null;
		groupName = null;
		watchLaterOnly = false;
		source = 'all';
		sidebarOpen = false;
		if (page.url.search) goto('/', { replaceState: true });
		loadVideos(true);
	}

	function selectSaved() {
		searchQuery = '';
		channelId = null;
		playlistId = null;
		groupName = null;
		watchLaterOnly = false;
		source = 'saved';
		sidebarOpen = false;
		loadVideos(true);
	}

	function selectWatchLater() {
		searchQuery = '';
		channelId = null;
		playlistId = null;
		groupName = null;
		source = 'all';
		watchLaterOnly = true;
		sidebarOpen = false;
		loadVideos(true);
	}

	function selectChannel(id: string) {
		searchQuery = '';
		channelId = id;
		playlistId = null;
		groupName = null;
		watchLaterOnly = false;
		source = 'channels';
		sidebarOpen = false;
		loadVideos(true);
	}

	function selectPlaylist(id: string) {
		searchQuery = '';
		playlistId = id;
		channelId = null;
		groupName = null;
		watchLaterOnly = false;
		source = 'playlists';
		sidebarOpen = false;
		loadVideos(true);
	}

	function selectGroup(group: string) {
		searchQuery = '';
		groupName = group;
		channelId = null;
		playlistId = null;
		watchLaterOnly = false;
		source = 'channels';
		sidebarOpen = false;
		loadVideos(true);
	}

	function selectSource(next: 'all' | 'channels' | 'playlists' | 'saved') {
		searchQuery = '';
		source = next;
		channelId = null;
		playlistId = null;
		groupName = null;
		watchLaterOnly = false;
		loadVideos(true);
	}

	function runSearch(q: string) {
		searchQuery = q;
		goto(`/?q=${encodeURIComponent(q)}`);
	}

	async function handleSaveSearch() {
		const q = searchQuery.trim();
		if (!q) return;
		const name = window.prompt('Name this saved search:', q);
		if (!name || !name.trim()) return;
		try {
			const res = await addSavedSearch(name.trim(), q);
			savedSearches = [res.saved_search, ...savedSearches];
		} catch (err) {
			errorMsg = err instanceof Error ? err.message : 'Failed to save search';
		}
	}

	async function handleDeleteSavedSearch(event: MouseEvent, id: string) {
		event.stopPropagation();
		try {
			await deleteSavedSearch(id);
			savedSearches = savedSearches.filter((s) => s.id !== id);
		} catch (err) {
			console.error(err);
		}
	}

	async function toggleWatchLaterCard(event: MouseEvent, video: VideoItem) {
		event.preventDefault();
		event.stopPropagation();
		const add = video.in_watch_later !== 1;
		try {
			const res = await setWatchLater(video.id, add);
			watchLaterCount = res.watch_later_count;
			if (watchLaterOnly && !add) {
				videos = videos.filter((v) => v.id !== video.id);
				total = Math.max(0, total - 1);
			} else {
				videos = videos.map((v) => (v.id === video.id ? { ...v, in_watch_later: res.in_watch_later } : v));
			}
		} catch (err) {
			console.error(err);
		}
	}

	async function toggleWatchedCard(event: MouseEvent, video: VideoItem) {
		event.preventDefault();
		event.stopPropagation();
		const nextWatched = video.watched !== 1;
		try {
			const res = await updateWatchState(video.id, { watched: nextWatched });
			if (unwatchedOnly && nextWatched) {
				videos = videos.filter((v) => v.id !== video.id);
				total = Math.max(0, total - 1);
			} else {
				videos = videos.map((v) => (v.id === video.id ? { ...v, watched: res.watched } : v));
			}
		} catch (err) {
			console.error(err);
		}
	}

	function watchHref(videoId: string): string {
		return playlistId ? `/watch/${videoId}?playlist=${encodeURIComponent(playlistId)}` : `/watch/${videoId}`;
	}

	function progressPercent(video: VideoItem): number {
		if (!video.duration_seconds || !video.progress_seconds || video.watched === 1) return 0;
		return Math.min(100, Math.round((video.progress_seconds / video.duration_seconds) * 100));
	}

	function getReasons(video: VideoItem | SearchResult): string[] {
		return 'match_reasons' in video ? video.match_reasons : [];
	}

	function getHighlightTokens(video: VideoItem | SearchResult): string[] {
		return 'highlight_tokens' in video ? video.highlight_tokens : [];
	}

	function reasonClass(r: string): string {
		return `reason-${r.toLowerCase().replace(/\s+/g, '-')}`;
	}

	let lastURLKey: string | null = null;
	$effect(() => {
		const sp = page.url.searchParams;
		const key = sp.toString();
		if (key === lastURLKey) return;
		lastURLKey = key;

		searchQuery = sp.get('q') ?? '';
		channelId = sp.get('channel');
		playlistId = sp.get('playlist') || sp.get('list');
		if (channelId) source = 'channels';
		else if (playlistId) source = 'playlists';
		else {
			const s = sp.get('source')?.toLowerCase();
			if (s === 'channels' || s === 'playlists' || s === 'saved' || s === 'all') source = s;
			else source = 'all';
		}
		watchLaterOnly = sp.get('watch_later') === '1';
		unwatchedOnly = sp.get('unwatched') === '1';
		includeShorts = sp.get('shorts') === '1';
		loadVideos(true);
	});

	onMount(() => {
		loadSidebar();
	});
</script>

<svelte:head>
	<title>{searchQuery ? `Search: ${searchQuery} — MyTube` : 'MyTube — Home'}</title>
</svelte:head>

<div class="app-layout">
	<aside class={['app-sidebar', { open: sidebarOpen }]}>
		<div class="nav-section">
			<button
				class={[
					'nav-item',
					{ active: !searchQuery && !watchLaterOnly && source === 'all' && !channelId && !playlistId && !groupName }
				]}
				onclick={clearFiltersAndSearch}
			>
				<svg viewBox="0 0 24 24"><path d="M10 20v-6h4v6h5v-8h3L12 3 2 12h3v8z" /></svg>
				<span class="nav-item-title">All Videos</span>
			</button>

			<button class={['nav-item', { active: source === 'saved' && !watchLaterOnly && !searchQuery }]} onclick={selectSaved}>
				<svg viewBox="0 0 24 24">
					<path d="M17 3H7c-1.1 0-1.99.9-1.99 2L5 21l7-3 7 3V5c0-1.1-.9-2-2-2zm0 15l-5-2.18L7 18V5h10v13z" />
				</svg>
				<span class="nav-item-title">Saved Videos</span>
				{#if savedCount > 0}<span class="nav-badge">{savedCount}</span>{/if}
			</button>

			<button class={['nav-item', { active: watchLaterOnly && !searchQuery }]} onclick={selectWatchLater}>
				<svg viewBox="0 0 24 24">
					<path
						d="M12 2C6.5 2 2 6.5 2 12s4.5 10 10 10 10-4.5 10-10S17.5 2 12 2zm4.2 14.2L11 13V7h1.5v5.2l4.5 2.7-.8 1.3z"
					/>
				</svg>
				<span class="nav-item-title">Watch Later</span>
				{#if watchLaterCount > 0}<span class="nav-badge">{watchLaterCount}</span>{/if}
			</button>
		</div>

		{#if savedSearches.length > 0}
			<div class="nav-section">
				<div class="nav-section-title"><span>Saved Searches</span></div>
				{#each savedSearches as ss (ss.id)}
					<div class={['nav-item', { active: searchQuery === ss.query }]} style="padding-right: 4px;">
						<button
							style="flex: 1; min-width: 0; border: none; background: none; text-align: left; cursor: pointer; overflow: hidden; text-overflow: ellipsis; white-space: nowrap;"
							onclick={() => runSearch(ss.query)}
							title={ss.query}
						>
							{ss.name}
						</button>
						<button
							class="btn-icon"
							style="width: 24px; height: 24px; font-size: 14px;"
							title="Delete saved search"
							onclick={(e) => handleDeleteSavedSearch(e, ss.id)}
						>
							&times;
						</button>
					</div>
				{/each}
			</div>
		{/if}

		<div class="nav-section">
			<button class="nav-section-title" style="width:100%; border:none; background:none;" onclick={() => (showPlaylists = !showPlaylists)}>
				<span>Playlists</span>
				<span>{showPlaylists ? '▾' : '▸'}</span>
			</button>
			{#if showPlaylists}
				{#each playlists as pl (pl.id)}
					<button
						class={['nav-item', { active: playlistId === pl.id && !searchQuery }]}
						onclick={() => selectPlaylist(pl.id)}
					>
						{#if pl.thumbnail}
							<img class="channel-avatar playlist" src={pl.thumbnail} alt="" loading="lazy" referrerpolicy="no-referrer" />
						{:else}
							<span class="channel-avatar playlist"></span>
						{/if}
						<span class="nav-item-title" title={pl.title}>{pl.title}</span>
						{#if pl.unwatched_count > 0}<span class="nav-badge">{pl.unwatched_count}</span>{/if}
					</button>
				{/each}
			{/if}
		</div>

		<div class="nav-section">
			<button class="nav-section-title" style="width:100%; border:none; background:none;" onclick={() => (showChannels = !showChannels)}>
				<span>Channels</span>
				<span>{showChannels ? '▾' : '▸'}</span>
			</button>
			{#if showChannels}
				{#each groupedChannels as [group, list] (group)}
					<button class="nav-section-title" style="width:100%; border:none; background:none;" onclick={() => selectGroup(group)}>
						<span>{group}</span>
						<span>({list.length})</span>
					</button>
					{#each list as ch (ch.id)}
						<button
							class={['nav-item', { active: channelId === ch.id && !searchQuery }]}
							onclick={() => selectChannel(ch.id)}
						>
							{#if ch.thumbnail}
								<img class="channel-avatar" src={ch.thumbnail} alt="" loading="lazy" referrerpolicy="no-referrer" />
							{:else}
								<span class="channel-avatar"></span>
							{/if}
							<span class="nav-item-title" title={ch.title}>{ch.title}</span>
							{#if ch.unwatched_count > 0}<span class="nav-badge">{ch.unwatched_count}</span>{/if}
						</button>
					{/each}
				{/each}
			{/if}
		</div>
	</aside>

	<section class="app-content">
		{#if !searchQuery}
			<div class="filter-bar">
				<div class="filter-group">
					<button class={['chip-btn', { active: source === 'all' && !watchLaterOnly }]} onclick={() => selectSource('all')}>
						All Sources
					</button>
					<button class={['chip-btn', { active: source === 'channels' && !watchLaterOnly }]} onclick={() => selectSource('channels')}>
						Channels
					</button>
					<button class={['chip-btn', { active: source === 'playlists' && !watchLaterOnly }]} onclick={() => selectSource('playlists')}>
						Playlists
					</button>
					<button class={['chip-btn', { active: source === 'saved' && !watchLaterOnly }]} onclick={() => selectSource('saved')}>
						Saved Videos
					</button>
				</div>

				<div class="filter-group">
					{#each ['all', 'today', 'week', 'month'] as r (r)}
						<button
							class={['chip-btn', { active: dateRange === r }]}
							onclick={() => {
								dateRange = r as 'all' | 'today' | 'week' | 'month';
								loadVideos(true);
							}}
						>
							{r === 'all' ? 'All Time' : r === 'today' ? 'Today' : r === 'week' ? 'This Week' : 'This Month'}
						</button>
					{/each}
				</div>

				{#if playlistId}
					<div class="filter-group">
						<button
							class={['chip-btn', { active: playlistSort === 'playlist' }]}
							onclick={() => {
								playlistSort = 'playlist';
								loadVideos(true);
							}}
						>
							Playlist Order
						</button>
						<button
							class={['chip-btn', { active: playlistSort === 'newest' }]}
							onclick={() => {
								playlistSort = 'newest';
								loadVideos(true);
							}}
						>
							Newest First
						</button>
					</div>
				{/if}

				<div class="filter-group">
					<label class="toggle-label">
						<input type="checkbox" bind:checked={unwatchedOnly} onchange={() => loadVideos(true)} />
						<span>Unwatched only</span>
					</label>
					<label class="toggle-label">
						<input type="checkbox" bind:checked={includeShorts} onchange={() => loadVideos(true)} />
						<span>Show Shorts</span>
					</label>
				</div>
			</div>
		{:else}
			<div class="search-meta-banner">
				<div class="search-meta-top">
					<div style="display: flex; align-items: center; gap: 10px; flex-wrap: wrap;">
						<span style="font-weight: 600;">
							{total.toLocaleString()} result{total === 1 ? '' : 's'} for "{searchQuery}"
						</span>
						<button class="btn-pill" style="padding: 3px 10px; font-size: 0.78rem;" onclick={handleSaveSearch}>
							Save this search
						</button>
						<button class="btn-pill" style="padding: 3px 10px; font-size: 0.78rem;" onclick={clearFiltersAndSearch}>
							Clear &times;
						</button>
					</div>
					<div style="display: flex; align-items: center; gap: 8px;">
						<span style="font-size: 0.82rem; color: var(--text-secondary);">Sort:</span>
						<select
							class="form-input"
							style="padding: 4px 8px; font-size: 0.82rem;"
							bind:value={searchSort}
							onchange={() => loadVideos(true)}
						>
							<option value="relevance">Best Match</option>
							<option value="newest">Newest First</option>
							<option value="oldest">Oldest First</option>
							<option value="longest">Longest First</option>
						</select>
					</div>
				</div>

				{#if autoCorrected && correctedQuery}
					<div class="search-notice">
						Showing results for <strong>{correctedQuery}</strong>. Search instead for
						<button class="link-btn" onclick={() => runSearch(`"${originalQuery}"`)}>{originalQuery}</button>.
					</div>
				{/if}
				{#if didYouMean && !autoCorrected}
					<div class="search-notice">
						Did you mean: <button class="link-btn" onclick={() => runSearch(didYouMean)}>{didYouMean}</button>?
					</div>
				{/if}
				{#if ignoredTokens.length > 0}
					<div class="search-notice">Ignored unrecognized words: {ignoredTokens.join(', ')}</div>
				{/if}
				{#if indexingInProgress}
					<div class="search-notice">Some videos are still being indexed; results may be incomplete.</div>
				{/if}
			</div>
		{/if}

		{#if activeHeading}
			<div class="active-filter-heading">
				<h2>{activeHeading}</h2>
				<span style="color: var(--text-muted); font-size: 0.85rem;">({total.toLocaleString()})</span>
				<button class="btn-pill" style="padding: 2px 10px; font-size: 0.76rem;" onclick={clearFiltersAndSearch}>
					Clear filter &times;
				</button>
			</div>
		{/if}

		{#if errorMsg}
			<div class="alert-banner error" style="margin: 0 0 16px;">{errorMsg}</div>
		{/if}

		<div class="video-grid">
			{#if loading && videos.length === 0}
				<div class="empty-state">{searchQuery ? 'Searching library...' : 'Loading videos...'}</div>
			{:else if videos.length === 0}
				<div class="empty-state">
					<h3>{searchQuery ? 'No matching videos found' : 'No videos found'}</h3>
					<p>
						{searchQuery
							? 'Try fewer keywords, Hinglish/Devanagari terms, or inline filters like channel:name, unwatched, duration:>30m.'
							: 'Try switching source filters, date range, or turning off unwatched-only.'}
					</p>
				</div>
			{:else}
				{#each videos as video (video.id)}
					<article class={['video-card', { watched: video.watched === 1 }]}>
						<div class="thumbnail-wrapper">
							<a href={watchHref(video.id)}>
								<img
									class="video-thumbnail"
									src={video.thumbnail || '/placeholder.svg'}
									alt={video.title}
									loading="lazy"
									referrerpolicy="no-referrer"
								/>
							</a>
							{#if video.live_status === 'live'}
								<div class="duration-badge live-badge">LIVE</div>
							{:else if video.live_status === 'upcoming'}
								<div class="duration-badge" style="background: #555;">UPCOMING</div>
							{:else if video.duration_seconds > 0}
								<div class="duration-badge">{formatDuration(video.duration_seconds)}</div>
							{/if}

							{#if video.is_short === 1}
								<div class="short-badge">Short</div>
							{/if}
							{#if video.is_saved === 1}
								<div class="saved-badge">Saved</div>
							{/if}

							{#if progressPercent(video) > 0}
								<div class="progress-bar-container">
									<div class="progress-bar-fill" style="width: {progressPercent(video)}%;"></div>
								</div>
							{/if}

							<div class="card-quick-actions">
								<button
									class={['btn-card-action', { active: video.in_watch_later === 1 }]}
									title={video.in_watch_later === 1 ? 'Remove from Watch Later' : 'Watch Later'}
									onclick={(e) => toggleWatchLaterCard(e, video)}
								>
									<svg viewBox="0 0 24 24">
										<path
											d="M12 2C6.5 2 2 6.5 2 12s4.5 10 10 10 10-4.5 10-10S17.5 2 12 2zm4.2 14.2L11 13V7h1.5v5.2l4.5 2.7-.8 1.3z"
										/>
									</svg>
								</button>
								<button
									class={['btn-card-action', { active: video.watched === 1 }]}
									title={video.watched === 1 ? 'Mark unwatched' : 'Mark watched'}
									onclick={(e) => toggleWatchedCard(e, video)}
								>
									<svg viewBox="0 0 24 24">
										<path d="M9 16.2L4.8 12l-1.4 1.4L9 19 21 7l-1.4-1.4L9 16.2z" />
									</svg>
								</button>
							</div>
						</div>

						<div class="video-details">
							<button
								class="channel-avatar-sm"
								title={video.channel_title}
								onclick={() => selectChannel(video.channel_id)}
							>
								{#if video.channel_thumbnail}
									<img class="channel-avatar-sm" src={video.channel_thumbnail} alt="" loading="lazy" referrerpolicy="no-referrer" />
								{:else}
									{(video.channel_title || 'Y')[0]}
								{/if}
							</button>
							<div class="video-meta">
								{#if getReasons(video).length > 0}
									<div style="display: flex; gap: 4px; flex-wrap: wrap;">
										{#each getReasons(video).slice(0, 2) as r (r)}
											<span class={['badge-reason', reasonClass(r)]}>{r}</span>
										{/each}
									</div>
								{/if}
								<a href={watchHref(video.id)}>
									<h3 class="video-title" title={video.title}>
										{#each splitHighlights(video.title, getHighlightTokens(video)) as part, i (i)}
											{#if part.match}<mark class="hl">{part.text}</mark>{:else}{part.text}{/if}
										{/each}
									</h3>
								</a>
								<button class="video-channel" onclick={() => selectChannel(video.channel_id)}>
									{video.channel_title}
								</button>
								<div class="video-extra">
									<span>{formatRelativeTime(video.published_at)}</span>
									{#if video.watched === 1}
										<span class="watched-indicator">&#10003; Watched</span>
									{/if}
								</div>
							</div>
						</div>
					</article>
				{/each}
			{/if}
		</div>

		{#if hasMore}
			<div class="load-more-container">
				<button class="btn-pill" disabled={loading} onclick={() => loadVideos(false)}>
					{loading ? 'Loading...' : 'Load more videos'}
				</button>
			</div>
		{/if}
	</section>
</div>
