import type { Draft, TermDraft, PageDraftScope, FormDraft, ResultDelivery } from "./store";

/** Browser storage is an adapter for the workspace, never a server-save queue. */
export interface BrowserDraftData {
  drafts: Record<string, Draft>;
  receivedResults: Record<string, ResultDelivery>;
  termDrafts: Record<string, TermDraft>;
  formDrafts: Record<string, FormDraft>;
  pageScopes: Record<string, PageDraftScope>;
}
type Category = keyof BrowserDraftData;
interface RecordRow {
  id: string;
  userId: string;
  workspaceId: string;
  category: Category;
  key: string;
  value: unknown;
}
interface WorkspaceRow {
  id: string;
  userId: string;
  workspaceId: string;
  updatedAt: number;
}
const DATABASE = "poncis-page-drafts",
  VERSION = 1;
export const emptyBrowserDrafts = (): BrowserDraftData => ({
  drafts: {},
  receivedResults: {},
  termDrafts: {},
  formDrafts: {},
  pageScopes: {},
});

let database: Promise<IDBDatabase> | undefined;
function openDatabase(): Promise<IDBDatabase> {
  if (database) return database;
  database = new Promise<IDBDatabase>((resolve, reject) => {
    if (!globalThis.indexedDB) {
      reject(new Error("浏览器不支持草稿存储。"));
      return;
    }
    const request = indexedDB.open(DATABASE, VERSION);
    request.onupgradeneeded = () => {
      const db = request.result;
      db.createObjectStore("records", { keyPath: "id" }).createIndex(
        "workspace",
        ["userId", "workspaceId"],
      );
      db.createObjectStore("workspaces", { keyPath: "id" }).createIndex(
        "user",
        "userId",
      );
    };
    request.onerror = () => reject(request.error);
    request.onblocked = () =>
      reject(new Error("浏览器草稿存储被其他页面占用，请关闭旧页面后重试。"));
    request.onsuccess = () => {
      const db = request.result;
      db.onversionchange = () => {
        db.close();
        database = undefined;
      };
      resolve(db);
    };
  }).catch((error) => {
    database = undefined;
    throw error;
  });
  return database;
}
function requestResult<T>(request: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    request.onsuccess = () => resolve(request.result);
    request.onerror = () => reject(request.error);
  });
}
function transactionDone(tx: IDBTransaction): Promise<void> {
  return new Promise((resolve, reject) => {
    tx.oncomplete = () => resolve();
    tx.onabort = () => reject(tx.error || new Error("浏览器草稿写入已中断。"));
    tx.onerror = () => reject(tx.error);
  });
}
const workspaceKey = (userId: string, workspaceId: string) =>
  JSON.stringify([userId, workspaceId]);
const recordKey = (
  userId: string,
  workspaceId: string,
  category: Category,
  key: string,
) => JSON.stringify([userId, workspaceId, category, key]);

/** A new tab starts with a copy of the latest workspace; live tabs never overwrite one another. */
export async function readBrowserDrafts(
  userId: string,
  workspaceId: string,
): Promise<BrowserDraftData> {
  const db = await openDatabase();
  const tx = db.transaction(["records", "workspaces"], "readonly"),
    completed = transactionDone(tx);
  const workspaces = (await requestResult(
    tx.objectStore("workspaces").index("user").getAll(userId),
  )) as WorkspaceRow[];
  const own = workspaces.find((row) => row.workspaceId === workspaceId);
  const selected =
    own || workspaces.sort((a, b) => b.updatedAt - a.updatedAt)[0];
  const rows = selected
    ? ((await requestResult(
        tx
          .objectStore("records")
          .index("workspace")
          .getAll([userId, selected.workspaceId]),
      )) as RecordRow[])
    : [];
  await completed;
  const data = emptyBrowserDrafts();
  for (const row of rows) {
    if (!(row.category in data) || !row.value || typeof row.value !== "object") continue;
    if (row.category === "drafts" && row.key.startsWith("original:") && !currentSourceDraft(row.value)) continue;
    (data[row.category] as Record<string, unknown>)[row.key] = row.value;
  }
  return data;
}

/** Obsolete source ordering drafts are discarded at the storage boundary, never converted. */
function currentSourceDraft(value: object): boolean {
  const draft = value as Record<string, unknown>, changes = draft.sourceChanges;
  if (changes && typeof changes === "object" && "order_key" in changes) return false;
  if (draft.newSource === undefined) return true;
  if (!draft.newSource || typeof draft.newSource !== "object") return false;
  const order = (draft.newSource as Record<string, unknown>).order;
  return typeof order === "number" && Number.isSafeInteger(order) && order > 0;
}

/** Refuse secrets and binary upload selections instead of silently promising to restore them. */
function durableValue(value: unknown, field = ""): unknown {
  if (/(password|token|secret|credential|authorization|cookie)/i.test(field))
    throw new Error("密码和认证信息不能写入浏览器草稿。");
  if (
    value === null ||
    value === undefined ||
    typeof value === "boolean" ||
    typeof value === "number"
  )
    return value;
  if (typeof value === "string") {
    // Editable content can itself be a URL. Only access-link fields carry
    // infrastructure credentials; never inspect original/translation text.
    if (
      /^(?:url|preview|(?:preview|image|download|upload|signed|access)_?url)$/i.test(
        field,
      ) &&
      /^https?:\/\//i.test(value)
    ) {
      try {
        const url = new URL(value);
        if (
          [...url.searchParams.keys()].some((key) =>
            /signature|credential|token|^sig$|^x-amz-/i.test(key),
          )
        )
          throw new Error("临时访问链接不能写入浏览器草稿。");
      } catch (error) {
        if (
          error instanceof Error &&
          error.message === "临时访问链接不能写入浏览器草稿。"
        )
          throw error;
      }
    }
    return value;
  }
  if (Array.isArray(value)) return value.map((item) => durableValue(item));
  if (
    typeof value !== "object" ||
    Object.getPrototypeOf(value) !== Object.prototype
  )
    throw new Error("选中的上传文件不能写入浏览器草稿，请重新选择文件。");
  return Object.fromEntries(
    Object.entries(value)
      .filter(([, item]) => item !== undefined)
      .map(([key, item]) => [key, durableValue(item, key)]),
  );
}

/** Write only changed records, atomically with the workspace manifest. */
export async function writeBrowserDrafts(
  userId: string,
  workspaceId: string,
  before: BrowserDraftData,
  after: BrowserDraftData,
  force = false,
): Promise<void> {
  const changed: {
    category: Category;
    key: string;
    value: unknown;
    remove: boolean;
  }[] = [];
  for (const category of Object.keys(after) as Category[]) {
    for (const key of new Set([
      ...Object.keys(before[category]),
      ...Object.keys(after[category]),
    ])) {
      if (
        !force &&
        (before[category][key] === after[category][key] ||
          JSON.stringify(before[category][key]) ===
            JSON.stringify(after[category][key]))
      )
        continue;
      changed.push({
        category,
        key,
        value:
          after[category][key] === undefined
            ? undefined
            : durableValue(after[category][key]),
        remove: after[category][key] === undefined,
      });
    }
  }
  const db = await openDatabase(),
    tx = db.transaction(["records", "workspaces"], "readwrite"),
    completed = transactionDone(tx);
  const records = tx.objectStore("records");
  for (const row of changed) {
    const id = recordKey(userId, workspaceId, row.category, row.key);
    if (row.remove) records.delete(id);
    else
      records.put({
        id,
        userId,
        workspaceId,
        category: row.category,
        key: row.key,
        value: row.value,
      } satisfies RecordRow);
  }
  tx.objectStore("workspaces").put({
    id: workspaceKey(userId, workspaceId),
    userId,
    workspaceId,
    updatedAt: Date.now(),
  } satisfies WorkspaceRow);
  await completed;
}

/** Isolated browser restart/test setup; does not discard persisted work. */
export async function closeDraftDatabase(): Promise<void> {
  if (database) (await database).close();
  database = undefined;
}
