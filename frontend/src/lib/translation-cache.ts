import type { Translation } from "./types";

/** A delayed command receipt must not replace a newer copy of the shared translation. */
export function withTranslationReceipt(current: Translation[] | undefined, receipt: Translation): Translation[] {
  return current?.some(saved => saved.id === receipt.id && saved.version > receipt.version) ? current : [receipt];
}
