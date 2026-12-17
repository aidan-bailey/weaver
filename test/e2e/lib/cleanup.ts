/**
 * Runs `body`, then `cleanup` whatever `body` did. A clean-up that throws after `body` failed is logged with `label`,
 * so `body`'s error is the one reported; after a `body` that passed, it fails the test.
 */
export async function withCleanup<T>(label: string, body: () => Promise<T>, cleanup: () => Promise<void>): Promise<T> {
  let failed = false;
  try {
    return await body();
  } catch (err) {
    failed = true;
    throw err;
  } finally {
    try {
      await cleanup();
    } catch (cleanupErr) {
      if (!failed) throw cleanupErr;
      console.error(`${label}: clean-up failed after the test had failed: ${cleanupErr}`);
    }
  }
}
