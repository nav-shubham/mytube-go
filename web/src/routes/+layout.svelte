<script lang="ts">
	import '../app.css';
	import { onMount } from 'svelte';

	let { children } = $props();
	let theme = $state<'dark' | 'light'>('dark');

	onMount(() => {
		const attr = document.documentElement.getAttribute('data-theme');
		theme = attr === 'light' ? 'light' : 'dark';
	});

	function toggleTheme() {
		theme = theme === 'dark' ? 'light' : 'dark';
		document.documentElement.setAttribute('data-theme', theme);
		localStorage.setItem('mytube_theme', theme);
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

	<div class="header-right">
		<a href="/channels" class="btn-pill" title="Manage channels, playlists & saved videos (Phase 1B)">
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

{@render children()}
