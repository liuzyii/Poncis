import { useEffect, useRef, useState } from "react";
import { skipToken, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  FileImage,
  FileText,
  ImageOff,
  MoreHorizontal,
} from "lucide-react";
import { api, ApiError } from "../lib/api";
import { assetCacheTime, useAssetURL } from "../lib/asset-url";
import type { PageDetail, Page } from "../lib/types";
import { Button } from "./ui";
import { DraftIndicator } from "./draft-indicator";

export function FilePreview({
  file,
  index,
  onOpen,
  onManage,
  unsaved = false,
}: {
  file: Page;
  index: number;
  onOpen: () => void;
  onManage?: () => void;
  unsaved?: boolean;
}) {
  const name = file.display_name,
    client = useQueryClient(),
    ref = useRef<HTMLDivElement>(null),
    [visible, setVisible] = useState(false),
    [failed, setFailed] = useState(false);
  useEffect(() => {
    const observer = new IntersectionObserver(
      ([entry]) => setVisible(entry.isIntersecting),
      { rootMargin: "240px" },
    );
    if (ref.current) observer.observe(ref.current);
    return () => observer.disconnect();
  }, []);
  const detail = useQuery({
    queryKey: ["page", file.id],
    queryFn: ({ signal }) => api<PageDetail>(`/pages/${file.id}`, { signal }),
    enabled: visible,
    gcTime: assetCacheTime,
  });
  const detailDenied = detail.error instanceof ApiError && [401, 403, 404].includes(detail.error.status);
  const image = useAssetURL(file.kind === "image" ? file.asset_id || undefined : undefined, "cover", visible);
  // Dimensions are page metadata, not server state. Keeping them alongside the
  // cached URL prevents the card from changing shape when the route remounts.
  const ratioKey = ["asset-ratio", file.asset_id];
  const ratio = useQuery<number>({
    queryKey: ratioKey,
    queryFn: skipToken,
    enabled: false,
    gcTime: assetCacheTime,
  });
  const denied = detailDenied || (image.error instanceof ApiError && [401, 403, 404].includes(image.error.status));
  useEffect(() => setFailed(false), [image.data?.url]);
  const sourceCount = detail.data && !detailDenied ? detail.data.sources.length : null;
  return (
    <div ref={ref} className="file-preview-card">
      <button
        className="file-preview-image"
        style={{ aspectRatio: ratio.data ?? 2 / 3 }}
        onClick={onOpen}
        aria-label={`打开 ${name}`}
      >
        {image.data && !failed && !denied ? (
          <img
            src={image.data.url}
            alt={name}
            loading="lazy"
            decoding="async"
            onError={() => setFailed(true)}
            onLoad={(e) => {
              const { naturalWidth, naturalHeight } = e.currentTarget;
              if (naturalWidth && naturalHeight)
                client.setQueryData(ratioKey, naturalWidth / naturalHeight);
            }}
          />
        ) : (
          <span className="file-preview-placeholder">
            {file.kind === "text" ? (
              <FileText size={45} strokeWidth={1} />
            ) : failed || detailDenied || image.isError ? (
              <ImageOff size={42} strokeWidth={1} />
            ) : (
              <FileImage size={45} strokeWidth={1} />
            )}
            <small>
              {failed || detailDenied || image.isError
                ? "预览不可用"
                : file.kind === "text"
                  ? "文本原稿"
                  : image.isPending && visible && file.asset_id
                    ? "加载预览…"
                    : "暂无预览"}
            </small>
          </span>
        )}
      </button>
      <div className="file-preview-caption">
        <button onClick={onOpen}>
          <strong>{name}</strong>
          <small>
            <span className="preview-page-number">{String(index + 1).padStart(2, "0")}</span>
            <span aria-hidden="true">·</span>
            <span>{sourceCount !== null ? `${sourceCount} 个条目` : file.kind === "text" ? "文本" : "图片"}</span>
          </small>
        </button>
        {unsaved && <DraftIndicator name={name} />}
        {onManage && (
          <Button
            size="icon"
            variant="ghost"
            aria-label={`管理 ${name}`}
            onClick={onManage}
          >
            <MoreHorizontal size={17} />
          </Button>
        )}
      </div>
    </div>
  );
}
