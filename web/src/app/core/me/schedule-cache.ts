/**
 * The Angular service worker keeps the answers of the `my-schedule` data group (ngsw-config.json) in Cache Storage under
 * `ngsw:<scope>:data:...:my-schedule:...`. They belong to the person who signed in, so signing out deletes them.
 */
const SCHEDULE_CACHE = /^ngsw:.*:data:.*my-schedule/;

/** Deletes the cached schedule of the person; never rejects (no Cache Storage, or a failure, means nothing to clean). */
export async function clearScheduleCache(storage: CacheStorage | null = globalThis.caches ?? null): Promise<void> {
  if (!storage) {
    return;
  }
  try {
    const names = (await storage.keys()).filter((name) => SCHEDULE_CACHE.test(name));
    await Promise.all(names.map((name) => storage.delete(name)));
  } catch {
    // Best effort: a browser that refuses Cache Storage has nothing of ours in it.
  }
}
