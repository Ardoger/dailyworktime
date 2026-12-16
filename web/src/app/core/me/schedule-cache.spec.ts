import { clearScheduleCache } from './schedule-cache';

describe('clearScheduleCache', () => {
  const ours = 'ngsw:/:data:cache:my-schedule:cache';
  const others = ['ngsw:/:db:control', 'ngsw:/:1234:assets:app:cache', 'ngsw:/:data:cache:other-group:cache'];

  afterEach(async () => {
    for (const n of [ours, ...others]) {
      await caches.delete(n);
    }
  });

  it('deletes the my-schedule data group and nothing else', async () => {
    for (const n of [ours, ...others]) {
      await caches.open(n);
    }
    await clearScheduleCache();
    const left = await caches.keys();
    expect(left).not.toContain(ours);
    for (const n of others) {
      expect(left).toContain(n);
    }
  });

  it('does nothing without Cache Storage and swallows its failures', async () => {
    await expectAsync(clearScheduleCache(null)).toBeResolved();
    const broken = { keys: () => Promise.reject(new Error('denied')) } as unknown as CacheStorage;
    await expectAsync(clearScheduleCache(broken)).toBeResolved();
  });
});
