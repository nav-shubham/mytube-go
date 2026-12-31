<script lang="ts">
	import '../app.css';
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import {
		fetchBackfillStatus,
		fetchSuggestions,
		fetchSyncStatus,
		pauseBackfill,
		resumeBackfill,
		smartAdd,
		triggerSyncAll
	} from '$lib/api';
	import type { BackfillStatus, SearchSuggestion, SyncStatus } from '$lib/types';

	let { children } = $props();
	let theme = $state<'dark' | 'light'>('dark');

	// Search state
	let searchText = $state('');
	let suggestions = $state<SearchSuggestion[]>([]);
	let showSuggestions = $state(false);
	let suggestTimer: ReturnType<typeof setTimeout> | null = null;

	// Sync & backfill banners
	let syncStatus = $state<SyncStatus | null>(null);
	let backfillStatus = $state<BackfillStatus | null>(null);
	let backfillDismissed = $state(false);
	let bannerMsg = $state('');
	let bannerError = $state(false);

	// Quick Add modal
	let showQuickAdd = $state(false);
	let qaInput = $state('');
	let qaGroup = $state('');
	let qaStatus = $state('');
	let qaIsError = $state(false);
	let qaBusy = $state(false);
	let qaAmbiguous = $state(false);

	$effect(() => {
		const urlQ = page.url.searchParams.get('q');
		if (urlQ !== null && urlQ !== searchText) {
			searchText = urlQ;
		}
	});

	async function pollStatuses() {
		try {
			const [s, b] = await Promise.all([fetchSyncStatus(), fetchBackfillStatus()]);
			syncStatus = s;
			backfillStatus = b;
			if (s.quota_exceeded) {
				bannerMsg = 'YouTube API quota exceeded — serving cached SQLite data until reset.';
				bannerError = true;
			}
		} catch {
			// offline / restarting
		}
	}

	onMount(() => {
		const attr = document.documentElement.getAttribute('data-theme');
		theme = attr === 'light' ? 'light' : 'dark';
		pollStatuses();
		const id = setInterval(pollStatuses, 5000);
		return () => clearInterval(id);
	});

	function toggleTheme() {
		theme = theme === 'dark' ? 'light' : 'dark';
		document.documentElement.setAttribute('data-theme', theme);
		localStorage.setItem('mytube_theme', theme);
	}

	function handleSearchSubmit(event: SubmitEvent) {
		event.preventDefault();
		showSuggestions = false;
		const q = searchText.trim();
		if (q) {
			goto(`/?q=${encodeURIComponent(q)}`);
		} else {
			goto('/');
		}
	}

	function handleSearchInput() {
		if (suggestTimer) clearTimeout(suggestTimer);
		const q = searchText.trim();
		suggestTimer = setTimeout(async () => {
			try {
				const res = await fetchSuggestions(q);
				suggestions = res.suggestions;
				showSuggestions = suggestions.length > 0;
			} catch {
				suggestions = [];
			}
		}, 160);
	}

	function chooseSuggestion(s: SearchSuggestion) {
		showSuggestions = false;
		if (s.type === 'channel' && s.id) {
			goto(`/?channel=${encodeURIComponent(s.id)}`);
		} else if (s.type === 'playlist' && s.id) {
			goto(`/?playlist=${encodeURIComponent(s.id)}`);
		} else {
			searchText = s.title;
			goto(`/?q=${encodeURIComponent(s.title)}`);
		}
	}

	async function handleSyncClick() {
		bannerMsg = '';
		try {
			const res = await triggerSyncAll();
			bannerMsg = res.message;
			bannerError = false;
			pollStatuses();
		} catch (err) {
			bannerMsg = err instanceof Error ? err.message : 'Sync failed';
			bannerError = true;
		}
	}

	async function toggleBackfillPause() {
		if (!backfillStatus) return;
		try {
			if (backfillStatus.is_paused) {
				await resumeBackfill();
			} else {
				await pauseBackfill();
			}
			pollStatuses();
		} catch (err) {
			console.error(err);
		}
	}

	function openQuickAdd() {
		qaInput = '';
		qaGroup = '';
		qaStatus = '';
		qaIsError = false;
		qaAmbiguous = false;
		showQuickAdd = true;
	}

	async function submitQuickAdd(targetType?: string) {
		const raw = qaInput.trim();
		if (!raw) return;
		qaBusy = true;
		qaStatus = 'Resolving on YouTube...';
		qaIsError = false;
		qaAmbiguous = false;
		try {
			const res = await smartAdd(raw, qaGroup.trim(), targetType);
			if (res.ambiguous) {
				qaAmbiguous = true;
				qaStatus = '';
				return;
			}
			qaStatus = res.message || 'Added!';
			setTimeout(() => {
				showQuickAdd = false;
				window.location.reload();
			}, 900);
		} catch (err) {
			qaIsError = true;
			qaStatus = err instanceof Error ? err.message : 'Failed to add link';
		} finally {
			qaBusy = false;
		}
	}
</script>

<header class="app-header">
	<div class="header-left">
		<a href="/" class="brand">
			<span class="brand-icon">
				<svg viewBox="0 0 24 24"><path d="M8 5v14l11-7z" /></svg>
			</span>
			<span>MyTube</span>
			<span class="brand-tag">PERSONAL</span>
		</a>
	</div>

	<div class="header-center">
		<form class="search-box" onsubmit={handleSearchSubmit}>
			<input
				type="text"
				bind:value={searchText}
				oninput={handleSearchInput}
				onfocus={handleSearchInput}
				onblur={() => setTimeout(() => (showSuggestions = false), 180)}
				placeholder="Search videos, channels, playlists (supports Hindi, typos, filters)..."
				autocomplete="off"
			/>
			<button type="submit" title="Search" aria-label="Search">
				<svg viewBox="0 0 24 24">
					<path
						d="M15.5 14h-.79l-.28-.27A6.471 6.471 0 0 0 16 9.5 6.5 6.5 0 1 0 9.5 16c1.61 0 3.09-.59 4.23-1.57l.27.28v.79l5 4.99L20.49 19l-4.99-5zm-6 0C7.01 14 5 11.99 5 9.5S7.01 5 9.5 5 14 7.01 14 9.5 11.99 14 9.5 14z"
					/>
				</svg>
			</button>
		</form>

		{#if showSuggestions && suggestions.length > 0}
			<div class="search-suggestions">
				{#each suggestions as s, idx (idx)}
					<button type="button" class="suggestion-item" onmousedown={() => chooseSuggestion(s)}>
						{#if s.thumbnail}
							<img
								class={['channel-avatar', { playlist: s.type === 'playlist' }]}
								src={s.thumbnail}
								alt=""
								referrerpolicy="no-referrer"
							/>
						{:else}
							<span style="width: 22px; text-align: center; color: var(--text-muted);">
								{s.type === 'history' ? '↺' : s.type === 'playlist' ? '☰' : '●'}
							</span>
						{/if}
						<span style="flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap;">
							{s.title}
						</span>
						<span style="font-size: 0.72rem; color: var(--text-muted);">{s.type}</span>
					</button>
				{/each}
			</div>
		{/if}
	</div>

	<div class="header-right">
		<button class="btn-icon" onclick={openQuickAdd} title="Add Video, Playlist, or Channel" aria-label="Quick add">
			<svg viewBox="0 0 24 24"><path d="M19 13h-6v6h-2v-6H5v-2h6V5h2v6h6v2z" /></svg>
		</button>
		<button class="btn-pill" onclick={handleSyncClick} title="Sync all channels and playlists">
			<svg
				class={[{ spinning: syncStatus?.is_syncing }]}
				style="width: 15px; height: 15px; fill: currentColor;"
				viewBox="0 0 24 24"
			>
				<path
					d="M12 4V1L8 5l4 4V6c3.31 0 6 2.69 6 6 0 1.01-.25 1.97-.7 2.8l1.46 1.46A7.93 7.93 0 0 0 20 12c0-4.42-3.58-8-8-8zm0 14c-3.31 0-6-2.69-6-6 0-1.01.25-1.97.7-2.8L5.24 7.74A7.93 7.93 0 0 0 4 12c0 4.42 3.58 8 8 8v3l4-4-4-4v3z"
				/>
			</svg>
			<span>{syncStatus?.is_syncing ? 'Syncing...' : 'Sync'}</span>
		</button>
		<a href="/channels" class="btn-pill" title="Manage channels, playlists, saved videos & synonyms">
			Manage
		</a>
		<button class="btn-icon" onclick={toggleTheme} title="Toggle dark/light mode" aria-label="Toggle theme">
			{#if theme === 'dark'}
				<svg viewBox="0 0 24 24">
					<path
						d="M12 7c-2.76 0-5 2.24-5 5s2.24 5 5 5 5-2.24 5-5-2.24-5-5-5zM2 13h2c.55 0 1-.45 1-1s-.45-1-1-1H2c-.55 0-1 .45-1 1s.45 1 1 1zm18 0h2c.55 0 1-.45 1-1s-.45-1-1-1h-2c-.55 0-1 .45-1 1s.45 1 1 1zM11 2v2c0 .55.45 1 1 1s1-.45 1-1V2c0-.55-.45-1-1-1s-1 .45-1 1zm0 18v2c0 .55.45 1 1 1s1-.45 1-1v-2c0-.55-.45-1-1-1s-1 .45-1 1zM5.99 4.58a.996.996 0 0 0-1.41 0 .996.996 0 0 0 0 1.41l1.06 1.06c.39.39 1.03.39 1.41 0s.39-1.03 0-1.41L5.99 4.58zm12.37 12.37a.996.996 0 0 0-1.41 0 .996.996 0 0 0 0 1.41l1.06 1.06c.39.39 1.03.39 1.41 0s.39-1.03 0-1.41l-1.06-1.06zm1.06-10.96a.996.996 0 0 0 0-1.41.996.996 0 0 0-1.41 0l-1.06 1.06c-.39.39-.39 1.03 0 1.41s1.03.39 1.41 0l1.06-1.06zM7.05 18.36a.996.996 0 0 0 0-1.41.996.996 0 0 0-1.41 0l-1.06 1.06c-.39.39-.39 1.03 0 1.41s1.03.39 1.41 0l1.06-1.06z"
					/>
				</svg>
			{:else}
				<svg viewBox="0 0 24 24">
					<path
						d="M12.3 2a10 10 0 0 0-1.9 19.8 10 10 0 0 0 11.6-11.6A10 10 0 0 0 12.3 2zm-1.1 17.8A8 8 0 1 1 18 10.6a8 8 0 0 1-6.8 9.2z"
					/>
				</svg>
			{/if}
		</button>
	</div>
</header>

{#if syncStatus && !syncStatus.has_api_key}
	<div class="alert-banner error">
		<strong>YouTube API key missing:</strong> Set <code>YOUTUBE_API_KEY</code> in <code>.env</code> (in the repo folder
		or <code>MYTUBE_DATA_DIR</code>) to add/sync channels, playlists, and videos. Cached SQLite data continues to work.
	</div>
{/if}

{#if bannerMsg}
	<div class={['alert-banner', { error: bannerError }]} style="display: flex; justify-content: space-between; align-items: center;">
		<span>{bannerMsg}</span>
		<button class="btn-icon" style="width: 24px; height: 24px;" onclick={() => (bannerMsg = '')}>&times;</button>
	</div>
{/if}

{#if !backfillDismissed && backfillStatus && backfillStatus.enabled && backfillStatus.status !== 'all_done' && backfillStatus.summary.total_items > 0}
	<div class="backfill-banner">
		<div>
			<span
				class={[
					'pulse-dot',
					{
						paused: backfillStatus.is_paused,
						quota: backfillStatus.status === 'paused_quota'
					}
				]}
			></span>
			{#if backfillStatus.status === 'paused_quota'}
				Backfill paused: daily quota reached ({backfillStatus.quota_used_today}/{backfillStatus.quota_limit}) · resets at midnight PT
			{:else if backfillStatus.is_paused}
				Backfill paused · Quota used today: {backfillStatus.quota_used_today}/{backfillStatus.quota_limit}
			{:else}
				Backfill: {backfillStatus.summary.done_items}/{backfillStatus.summary.total_items} complete · Quota: {backfillStatus.quota_used_today}/{backfillStatus.quota_limit}
				{#if backfillStatus.current_item} · {backfillStatus.current_item}{/if}
				{#if backfillStatus.seconds_to_next_batch > 0} · next in {backfillStatus.seconds_to_next_batch}s{/if}
			{/if}
		</div>
		<div style="display: flex; gap: 6px; align-items: center;">
			{#if backfillStatus.status !== 'paused_quota'}
				<button class="btn-pill" style="padding: 3px 10px; font-size: 0.76rem;" onclick={toggleBackfillPause}>
					{backfillStatus.is_paused ? 'Resume' : 'Pause'}
				</button>
			{/if}
			<button class="btn-icon" style="width: 24px; height: 24px;" onclick={() => (backfillDismissed = true)}>&times;</button>
		</div>
	</div>
{/if}

{#if showQuickAdd}
	<div class="modal-backdrop">
		<div class="modal-box">
			<div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 10px;">
				<h3 style="font-size: 1.1rem;">Add to MyTube</h3>
				<button class="btn-icon" style="width: 28px; height: 28px;" onclick={() => (showQuickAdd = false)}>&times;</button>
			</div>
			<p style="font-size: 0.84rem; color: var(--text-secondary); margin-bottom: 12px;">
				Paste any YouTube video, playlist, or channel URL / @handle.
			</p>
			<form
				onsubmit={(e) => {
					e.preventDefault();
					submitQuickAdd();
				}}
			>
				<input
					type="text"
					class="form-input"
					style="width: 100%; margin-bottom: 10px;"
					bind:value={qaInput}
					placeholder="https://www.youtube.com/watch?v=... or playlist or @channel"
					required
				/>
				<input
					type="text"
					class="form-input"
					style="width: 100%; margin-bottom: 12px;"
					bind:value={qaGroup}
					placeholder="Optional group name (e.g. Tech, Study)"
				/>

				{#if qaAmbiguous}
					<div style="background: var(--bg-surface-hover); padding: 10px; border-radius: 6px; margin-bottom: 12px;">
						<p style="font-size: 0.84rem; font-weight: 600; margin-bottom: 8px;">
							This link contains both a video and a playlist. Which would you like to add?
						</p>
						<div style="display: flex; gap: 8px;">
							<button type="button" class="btn-pill" onclick={() => submitQuickAdd('video')}>Video only</button>
							<button type="button" class="btn-pill btn-primary" onclick={() => submitQuickAdd('playlist')}>
								Full playlist
							</button>
						</div>
					</div>
				{/if}

				{#if qaStatus}
					<div
						style="font-size: 0.84rem; margin-bottom: 10px; color: {qaIsError ? 'var(--accent-red)' : 'var(--accent-green)'};"
					>
						{qaStatus}
					</div>
				{/if}

				<div style="display: flex; justify-content: flex-end; gap: 8px;">
					<button type="button" class="btn-pill" onclick={() => (showQuickAdd = false)}>Cancel</button>
					<button type="submit" class="btn-pill btn-primary" disabled={qaBusy}>
						{qaBusy ? 'Adding...' : 'Add Link'}
					</button>
				</div>
			</form>
		</div>
	</div>
{/if}

{@render children()}
