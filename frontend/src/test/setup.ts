import { afterEach, beforeEach } from "vitest";
import { cleanup } from "@testing-library/react";
import { IDBFactory } from "fake-indexeddb";
import { closeDraftDatabase } from "../lib/draft-persistence";
import { flushDraftPersistence, useWorkspace } from "../lib/store";
beforeEach(async () => {
  // reset() is an identity reset, not deletion of a user's recoverable browser work.
  // Every test gets its own browser database; restart tests explicitly keep this instance.
  useWorkspace.getState().reset();
  await flushDraftPersistence();
  await closeDraftDatabase();
  globalThis.indexedDB = new IDBFactory();
  sessionStorage.removeItem("poncis.draft-workspace");
});
afterEach(cleanup);
