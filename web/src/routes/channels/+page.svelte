<script lang="ts">
	import { onMount } from 'svelte';
	import {
		addSynonym,
		deleteChannel,
		deletePlaylist,
		deleteSavedVideo,
		deleteSynonym,
		fetchChannels,
		fetchPlaylists,
		fetchSavedVideos,
		fetchSynonyms,
		prioritizeChannelBackfill,
		prioritizePlaylistBackfill,
		smartAdd,
		triggerSyncAll,
		triggerSyncChannel,
		triggerSyncPlaylist,
		updateChannel,
		updatePlaylist
	} from '$lib/api';
	import { formatDuration, formatRelativeTime } from '$lib/format';
	import type { Channel, Playlist, Synonym, VideoItem } from '$lib/types';

	let tab = $state<'channels' | 'playlists' | 'saved' | 'synonyms'>('channels');
	let channels = $state<Channel[]>([]);
	let playlists = $state<Playlist[]>([]);
	let savedVideos = $state<VideoItem[]>([]);
	let synonyms = $state<Synonym[]>([]);

	// Smart add form
	let addInput = $state('');
	let addGroup = $state('');
	let addStatus = $state('');
	let addIsError = $state(false);
	let addBusy = $state(false);
	let ambiguous = $state(false);

	// Synonyms form
	let synTerm = $state('');
	let synAlias = $state('');
	let synStatus = $state('');
	let synIsError = $state(false);

	// Edit group modal
	let editTarget = $state<{ kind: 'channel' | 'playlist'; id: string; title: string; group: string } | null>(null);
	let editBusy = $state(false);

	async function loadAll() {
		try {
			const [ch, pl, sv, sy] = await Promise.all([
				fetchChannels(),
				fetchPlaylists(),
				fetchSavedVideos(),
				fetchSynonyms()
			]);
			channels = ch.channels;
			playlists = pl.playlists;
			savedVideos = sv.saved_videos;
			synonyms = sy.synonyms;
		} catch (err) {
			console.error('Manage load error:', err);
		}
	}

	onMount(() => {
		loadAll();
	});

	function backfillPct(status: string, fetched: number, total: number): number {
		if (total > 0) return Math.min(100, Math.round((fetched / total) * 100));
		return status === 'done' ? 100 : 0;
	}

	async function submitSmartAdd(targetType?: string) {
		const raw = addInput.trim();
		if (!raw) return;
		addBusy = true;
		addIsError = false;
		ambiguous = false;
		addStatus = 'Resolving link on YouTube...';
		try {
			const res = await smartAdd(raw, addGroup.trim(), targetType);
			if (res.ambiguous) {
				ambiguous = true;
				addStatus = '';
				return;
			}
			addStatus = res.message || 'Added successfully!';
			addInput = '';
			await loadAll();
		} catch (err) {
			addIsError = true;
			addStatus = err instanceof Error ? err.message : 'Failed to add link';
		} finally {
			addBusy = false;
		}
	}

	async function submitSynonym(event: SubmitEvent) {
		event.preventDefault();
		if (!synTerm.trim() || !synAlias.trim()) return;
		synIsError = false;
		try {
			await addSynonym(synTerm.trim(), synAlias.trim());
			synTerm = '';
			synAlias = '';
			synStatus = 'Synonym added.';
			const sy = await fetchSynonyms();
			synonyms = sy.synonyms;
		} catch (err) {
			synIsError = true;
			synStatus = err instanceof Error ? err.message : 'Failed to add synonym';
		}
	}

	async function saveEdit() {
		if (!editTarget) return;
		editBusy = true;
		try {
			const group = editTarget.group.trim() || (editTarget.kind === 'channel' ? 'General' : 'Playlists');
			if (editTarget.kind === 'channel') {
				await updateChannel(editTarget.id, group);
			} else {
				await updatePlaylist(editTarget.id, group);
			}
			editTarget = null;
			await loadAll();
		} catch (err) {
			window.alert(err instanceof Error ? err.message : 'Update failed');
		} finally {
			editBusy = false;
		}
	}

	async function removeChannel(ch: Channel) {
		if (!window.confirm(`Remove channel "${ch.title}"? Unreferenced videos will be deleted.`)) return;
		try {
			await deleteChannel(ch.id);
			await loadAll();
		} catch (err) {
			window.alert(err instanceof Error ? err.message : 'Delete failed');
		}
	}

	async function removePlaylist(pl: Playlist) {
		if (!window.confirm(`Remove playlist "${pl.title}"? Unreferenced videos will be deleted.`)) return;
		try {
			await deletePlaylist(pl.id);
			await loadAll();
		} catch (err) {
			window.alert(err instanceof Error ? err.message : 'Delete failed');
		}
	}

	async function removeSaved(v: VideoItem) {
		if (!window.confirm(`Remove "${v.title}" from saved videos?`)) return;
		try {
			await deleteSavedVideo(v.id);
			await loadAll();
		} catch (err) {
			window.alert(err instanceof Error ? err.message : 'Delete failed');
		}
	}

	async function removeSynonym(s: Synonym) {
		try {
			await deleteSynonym(s.id);
			synonyms = synonyms.filter((x) => x.id !== s.id);
		} catch (err) {
			window.alert(err instanceof Error ? err.message : 'Delete failed');
		}
	}

	async function handleAction(fn: () => Promise<unknown>, doneMsg?: string) {
		try {
			await fn();
			if (doneMsg) {
				addIsError = false;
				addStatus = doneMsg;
			}
			await loadAll();
		} catch (err) {
			window.alert(err instanceof Error ? err.message : 'Action failed');
		}
	}
</script>

<svelte:head>
	<title>Manage Content — MyTube</title>
</svelte:head>

<div class="manage-container">
	<div style="display: flex; justify-content: space-between; align-items: center; gap: 12px; margin-bottom: 18px; flex-wrap: wrap;">
		<div>
			<h1 style="font-size: 1.45rem; font-weight: 700;">Manage Content</h1>
			<p style="color: var(--text-secondary); font-size: 0.88rem;">
				Add channels, playlists, or single videos by link, manage backfill, and configure search synonyms.
			</p>
		</div>
		<a href="/" class="btn-pill">&larr; Back to Feed</a>
	</div>

	<div class="card-box">
		<h2 style="font-size: 1.05rem; margin-bottom: 4px;">Smart Add Link</h2>
		<p style="font-size: 0.82rem; color: var(--text-secondary); margin-bottom: 10px;">
			Auto-detects channels (<code>@handle</code>, <code>/channel/UC...</code>), playlists, and individual videos.
		</p>
		<form
			onsubmit={(e) => {
				e.preventDefault();
				submitSmartAdd();
			}}
		>
			<div class="form-row">
				<input
					type="text"
					class="form-input"
					style="flex: 1; min-width: 240px;"
					bind:value={addInput}
					placeholder="youtube.com/watch?v=..., playlist?list=PL..., or @channel"
					required
				/>
				<input
					type="text"
					class="form-input"
					style="width: 170px;"
					bind:value={addGroup}
					placeholder="Group (e.g. Tech)"
				/>
				<button type="submit" class="btn-pill btn-primary" disabled={addBusy}>
					{addBusy ? 'Adding...' : '+ Add Link'}
				</button>
			</div>

			{#if ambiguous}
				<div style="margin-top: 10px; padding: 10px; border-radius: 6px; background: var(--bg-surface-hover);">
					<p style="font-size: 0.85rem; font-weight: 600; margin-bottom: 8px;">
						This link contains both a video and a playlist. Choose one:
					</p>
					<div style="display: flex; gap: 8px;">
						<button type="button" class="btn-pill" onclick={() => submitSmartAdd('video')}>Add Video Only</button>
						<button type="button" class="btn-pill btn-primary" onclick={() => submitSmartAdd('playlist')}>
							Add Full Playlist
						</button>
					</div>
				</div>
			{/if}

			{#if addStatus}
				<div style="margin-top: 10px; font-size: 0.85rem; color: {addIsError ? 'var(--accent-red)' : 'var(--accent-green)'};">
					{addStatus}
				</div>
			{/if}
		</form>
	</div>

	<div class="tabs-nav">
		<button class={['tab-btn', { active: tab === 'channels' }]} onclick={() => (tab = 'channels')}>
			Channels ({channels.length})
		</button>
		<button class={['tab-btn', { active: tab === 'playlists' }]} onclick={() => (tab = 'playlists')}>
			Playlists ({playlists.length})
		</button>
		<button class={['tab-btn', { active: tab === 'saved' }]} onclick={() => (tab = 'saved')}>
			Saved Videos ({savedVideos.length})
		</button>
		<button class={['tab-btn', { active: tab === 'synonyms' }]} onclick={() => (tab = 'synonyms')}>
			Synonyms ({synonyms.length})
		</button>
	</div>

	{#if tab === 'channels'}
		<div class="card-box" style="padding: 0; overflow-x: auto;">
			<div style="padding: 14px 16px; border-bottom: 1px solid var(--border-color); display: flex; justify-content: space-between; align-items: center;">
				<strong>My Channels</strong>
				<button class="btn-pill" onclick={() => handleAction(triggerSyncAll, 'Sync started for all channels and playlists.')}>
					Sync All
				</button>
			</div>
			<table class="data-table">
				<thead>
					<tr>
						<th>Channel</th>
						<th>Group</th>
						<th>Backfill</th>
						<th>Videos</th>
						<th>Last Synced</th>
						<th style="text-align: right;">Actions</th>
					</tr>
				</thead>
				<tbody>
					{#if channels.length === 0}
						<tr><td colspan="6" style="text-align: center; padding: 30px; color: var(--text-muted);">No channels yet.</td></tr>
					{:else}
						{#each channels as ch (ch.id)}
							<tr>
								<td>
									<div style="display: flex; align-items: center; gap: 10px;">
										{#if ch.thumbnail}<img class="table-avatar" src={ch.thumbnail} alt="" referrerpolicy="no-referrer" />{:else}<div class="table-avatar"></div>{/if}
										<div>
											<a href="/?channel={encodeURIComponent(ch.id)}" style="font-weight: 600;">{ch.title}</a>
											<div style="font-size: 0.76rem; color: var(--text-muted);">{ch.handle || ch.id}</div>
										</div>
									</div>
								</td>
								<td><span class="status-pill">{ch.group_name}</span></td>
								<td style="min-width: 150px;">
									<div style="display: flex; justify-content: space-between; font-size: 0.76rem;">
										<span>{ch.backfill_fetched_count}/{ch.backfill_total_count || '?'}</span>
										<span class={['status-pill', ch.backfill_status]}>{ch.backfill_status}</span>
									</div>
									<div class="progress-track">
										<div class={['progress-fill', ch.backfill_status]} style="width: {backfillPct(ch.backfill_status, ch.backfill_fetched_count, ch.backfill_total_count)}%;"></div>
									</div>
								</td>
								<td><strong>{ch.video_count}</strong> ({ch.unwatched_count} new)</td>
								<td style="color: var(--text-secondary);">{ch.last_synced_at ? formatRelativeTime(ch.last_synced_at) : 'Never'}</td>
								<td>
									<div class="table-actions">
										<button class="btn-pill" onclick={() => handleAction(() => prioritizeChannelBackfill(ch.id), `Prioritized ${ch.title} for backfill.`)}>Backfill</button>
										<button class="btn-pill" onclick={() => handleAction(() => triggerSyncChannel(ch.id), `Sync started for ${ch.title}.`)}>Sync</button>
										<button class="btn-pill" onclick={() => (editTarget = { kind: 'channel', id: ch.id, title: ch.title, group: ch.group_name })}>Edit</button>
										<button class="btn-pill" style="color: var(--accent-red);" onclick={() => removeChannel(ch)}>Remove</button>
									</div>
								</td>
							</tr>
						{/each}
					{/if}
				</tbody>
			</table>
		</div>
	{:else if tab === 'playlists'}
		<div class="card-box" style="padding: 0; overflow-x: auto;">
			<table class="data-table">
				<thead>
					<tr>
						<th>Playlist</th>
						<th>Channel</th>
						<th>Group</th>
						<th>Backfill</th>
						<th>Videos</th>
						<th>Last Synced</th>
						<th style="text-align: right;">Actions</th>
					</tr>
				</thead>
				<tbody>
					{#if playlists.length === 0}
						<tr><td colspan="7" style="text-align: center; padding: 30px; color: var(--text-muted);">No playlists yet.</td></tr>
					{:else}
						{#each playlists as pl (pl.id)}
							<tr>
								<td>
									<div style="display: flex; align-items: center; gap: 10px;">
										{#if pl.thumbnail}<img class="table-avatar rect" src={pl.thumbnail} alt="" referrerpolicy="no-referrer" />{:else}<div class="table-avatar rect"></div>{/if}
										<div>
											<a href="/?playlist={encodeURIComponent(pl.id)}" style="font-weight: 600;">{pl.title}</a>
											<div style="font-size: 0.74rem; color: var(--text-muted);">{pl.id}</div>
										</div>
									</div>
								</td>
								<td style="color: var(--text-secondary);">{pl.channel_title || 'Unknown'}</td>
								<td><span class="status-pill">{pl.group_name}</span></td>
								<td style="min-width: 150px;">
									<div style="display: flex; justify-content: space-between; font-size: 0.76rem;">
										<span>{pl.backfill_fetched_count}/{pl.backfill_total_count || '?'}</span>
										<span class={['status-pill', pl.backfill_status]}>{pl.backfill_status}</span>
									</div>
									<div class="progress-track">
										<div class={['progress-fill', pl.backfill_status]} style="width: {backfillPct(pl.backfill_status, pl.backfill_fetched_count, pl.backfill_total_count)}%;"></div>
									</div>
								</td>
								<td><strong>{pl.video_count}</strong> ({pl.unwatched_count} new)</td>
								<td style="color: var(--text-secondary);">{pl.last_synced_at ? formatRelativeTime(pl.last_synced_at) : 'Never'}</td>
								<td>
									<div class="table-actions">
										<button class="btn-pill" onclick={() => handleAction(() => prioritizePlaylistBackfill(pl.id), `Prioritized ${pl.title} for backfill.`)}>Backfill</button>
										<button class="btn-pill" onclick={() => handleAction(() => triggerSyncPlaylist(pl.id, true), `Full sync started for ${pl.title}.`)}>Sync</button>
										<button class="btn-pill" onclick={() => (editTarget = { kind: 'playlist', id: pl.id, title: pl.title, group: pl.group_name })}>Edit</button>
										<button class="btn-pill" style="color: var(--accent-red);" onclick={() => removePlaylist(pl)}>Remove</button>
									</div>
								</td>
							</tr>
						{/each}
					{/if}
				</tbody>
			</table>
		</div>
	{:else if tab === 'saved'}
		<div class="card-box" style="padding: 0; overflow-x: auto;">
			<table class="data-table">
				<thead>
					<tr>
						<th>Video</th>
						<th>Channel</th>
						<th>Duration</th>
						<th style="text-align: right;">Actions</th>
					</tr>
				</thead>
				<tbody>
					{#if savedVideos.length === 0}
						<tr><td colspan="4" style="text-align: center; padding: 30px; color: var(--text-muted);">No saved single videos yet.</td></tr>
					{:else}
						{#each savedVideos as v (v.id)}
							<tr>
								<td>
									<div style="display: flex; align-items: center; gap: 10px;">
										<img class="table-avatar rect" style="width: 60px;" src={v.thumbnail || '/placeholder.svg'} alt="" referrerpolicy="no-referrer" />
										<a href="/watch/{v.id}" style="font-weight: 600;">{v.title}</a>
									</div>
								</td>
								<td style="color: var(--text-secondary);">{v.channel_title}</td>
								<td>{formatDuration(v.duration_seconds) || '--:--'}</td>
								<td>
									<div class="table-actions">
										<a href="/watch/{v.id}" class="btn-pill">Watch</a>
										<button class="btn-pill" style="color: var(--accent-red);" onclick={() => removeSaved(v)}>Remove</button>
									</div>
								</td>
							</tr>
						{/each}
					{/if}
				</tbody>
			</table>
		</div>
	{:else}
		<div class="card-box">
			<h3 style="font-size: 1rem; margin-bottom: 6px;">Add Synonym / Alias</h3>
			<p style="font-size: 0.82rem; color: var(--text-secondary); margin-bottom: 10px;">
				Searching either term expands to match both (e.g. <code>itr</code> &harr; <code>income tax return</code>).
			</p>
			<form class="form-row" onsubmit={submitSynonym}>
				<input type="text" class="form-input" style="flex: 1;" bind:value={synTerm} placeholder="Term (e.g. ITR)" required />
				<input type="text" class="form-input" style="flex: 1;" bind:value={synAlias} placeholder="Alias (e.g. income tax return)" required />
				<button type="submit" class="btn-pill btn-primary">+ Add Synonym</button>
			</form>
			{#if synStatus}
				<div style="margin-top: 8px; font-size: 0.82rem; color: {synIsError ? 'var(--accent-red)' : 'var(--accent-green)'};">
					{synStatus}
				</div>
			{/if}
		</div>

		<div class="card-box" style="padding: 0; overflow-x: auto;">
			<table class="data-table">
				<thead>
					<tr>
						<th>Term</th>
						<th>Alias</th>
						<th style="text-align: right;">Actions</th>
					</tr>
				</thead>
				<tbody>
					{#if synonyms.length === 0}
						<tr><td colspan="3" style="text-align: center; padding: 30px; color: var(--text-muted);">No synonyms configured.</td></tr>
					{:else}
						{#each synonyms as s (s.id)}
							<tr>
								<td style="font-weight: 600; color: var(--accent-blue);">{s.term}</td>
								<td>{s.alias}</td>
								<td style="text-align: right;">
									<button class="btn-pill" style="color: var(--accent-red);" onclick={() => removeSynonym(s)}>Remove</button>
								</td>
							</tr>
						{/each}
					{/if}
				</tbody>
			</table>
		</div>
	{/if}
</div>

{#if editTarget}
	<div class="modal-backdrop">
		<div class="modal-box">
			<h3 style="margin-bottom: 12px;">Edit {editTarget.kind === 'channel' ? 'Channel' : 'Playlist'} Group</h3>
			<div style="font-weight: 600; margin-bottom: 10px;">{editTarget.title}</div>
			<input type="text" class="form-input" style="width: 100%; margin-bottom: 16px;" bind:value={editTarget.group} />
			<div style="display: flex; justify-content: flex-end; gap: 8px;">
				<button class="btn-pill" onclick={() => (editTarget = null)}>Cancel</button>
				<button class="btn-pill btn-primary" disabled={editBusy} onclick={saveEdit}>Save</button>
			</div>
		</div>
	</div>
{/if}
