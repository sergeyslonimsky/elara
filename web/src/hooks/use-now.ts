import { useSyncExternalStore } from "react";

const TICK_MS = 1_000;

// A single shared wall-clock store: one interval serves every subscriber and
// runs only while at least one component is mounted. Reading the clock through
// an external store keeps render pure — `Date.now()` is never called during
// render, only in the subscription.
let now = Date.now();
const listeners = new Set<() => void>();
let timer: ReturnType<typeof setInterval> | undefined;

function tick(): void {
	now = Date.now();
	for (const listener of listeners) listener();
}

function subscribe(listener: () => void): () => void {
	listeners.add(listener);
	if (timer === undefined) {
		now = Date.now();
		timer = setInterval(tick, TICK_MS);
	}
	return () => {
		listeners.delete(listener);
		if (listeners.size === 0 && timer !== undefined) {
			clearInterval(timer);
			timer = undefined;
		}
	};
}

function getSnapshot(): number {
	return now;
}

/** useNow returns the current wall-clock time in ms, refreshed every second. */
export function useNow(): number {
	return useSyncExternalStore(subscribe, getSnapshot, getSnapshot);
}
