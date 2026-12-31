declare global {
	interface YTPlayer {
		getCurrentTime(): number;
		getDuration(): number;
		seekTo(seconds: number, allowSeekAhead: boolean): void;
		playVideo(): void;
		destroy(): void;
	}

	interface Window {
		YT?: {
			Player: new (
				el: string | HTMLElement,
				opts: {
					videoId: string;
					playerVars?: Record<string, string | number>;
					events?: {
						onReady?: () => void;
						onStateChange?: (event: { data: number }) => void;
					};
				}
			) => YTPlayer;
			PlayerState: {
				ENDED: number;
				PLAYING: number;
				PAUSED: number;
				BUFFERING: number;
				CUED: number;
			};
		};
		onYouTubeIframeAPIReady?: () => void;
	}
}

export {};
