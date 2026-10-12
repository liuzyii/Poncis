export function language(code: string) {
  return (
    (
      {
        ja: "日语",
        "zh-CN": "简体中文",
        "zh-Hans": "简体中文",
        "zh-TW": "繁体中文",
        "zh-Hant": "繁体中文",
        en: "英语",
        ko: "韩语",
        fr: "法语",
      } as Record<string, string>
    )[code] || code
  );
}
export const languageOptions = ["ja", "zh-CN", "zh-TW", "en", "ko", "fr"].map(value => ({ value, label: language(value) }));
