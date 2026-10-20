import { afterEach, beforeEach } from "vitest";
// Pure rules run in Node and do not load browser persistence fixtures.
if (typeof window !== "undefined") {
  const [{ cleanup }, { IDBFactory }, { closeDraftDatabase }, { flushDraftPersistence, useWorkspace }] =
    await Promise.all([
      import("@testing-library/react"), import("fake-indexeddb"),
      import("../lib/draft-persistence"), import("../lib/store"),
    ]);
  beforeEach(async () => {
    // reset() changes identity, not the user's recoverable browser work.
    // Each UI test gets an independent database; restart tests retain that instance.
    useWorkspace.getState().reset();
    await flushDraftPersistence();
    await closeDraftDatabase();
    globalThis.indexedDB = new IDBFactory();
    sessionStorage.removeItem("poncis.draft-workspace");
  });
  afterEach(cleanup);
}
