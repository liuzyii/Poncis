import { useEffect, useRef, useState } from "react";
import { skipToken, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  FileImage,
  FileText,
  Folder,
  ImageOff,
  MoreHorizontal,
} from "lucide-react";
import { api, ApiError } from "../lib/api";
import { assetCacheTime, useAssetURL } from "../lib/asset-url";
import type { FileDetail, ProjectFile } from "../lib/types";
import { Button } from "./ui";
import { DraftIndicator } from "./draft-indicator";

export function FilePreview({
  file,
  coverFileId,
  index,
  onOpen,
  onManage,
  count,
  unsaved = false,
}: {
  file: ProjectFile;
  coverFileId?: string;
  index: number;
  onOpen: () => void;
  onManage?: () => void;
  count?: number;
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
  const id = file.kind === "image" ? file.id : coverFileId;
  const detail = useQuery({
    queryKey: ["file", id],
    queryFn: ({ signal }) => api<FileDetail>(`/files/${id}`, { signal }),
    enabled: visible && !!id,
    gcTime: assetCacheTime,
  });
  const version = detail.data?.versions.find(
    (v) => v.id === detail.data?.file.active_version_id,
  );
  const detailDenied = detail.error instanceof ApiError && [401, 403, 404].includes(detail.error.status);
  const image = useAssetURL(version?.asset_id || undefined, "cover", visible && !detailDenied);
  // Dimensions are page metadata, not server state. Keeping them alongside the
  // cached URL prevents the card from changing shape when the route remounts.
  const ratioKey = ["asset-ratio", version?.asset_id];
  const ratio = useQuery<number>({
    queryKey: ratioKey,
    queryFn: skipToken,
    enabled: false,
    gcTime: assetCacheTime,
  });
  const denied = detailDenied || (image.error instanceof ApiError && [401, 403, 404].includes(image.error.status));
  useEffect(() => setFailed(false), [image.data?.url]);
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
            {file.kind === "folder" ? (
              <Folder size={52} strokeWidth={1} />
            ) : file.kind === "text" ? (
              <FileText size={45} strokeWidth={1} />
            ) : failed || detailDenied || image.isError ? (
              <ImageOff size={42} strokeWidth={1} />
            ) : (
              <FileImage size={45} strokeWidth={1} />
            )}
            <small>
              {failed || detailDenied || image.isError
                ? "预览不可用"
                : file.kind === "folder"
                  ? "文件夹"
                  : file.kind === "text"
                    ? "文本原稿"
                    : image.isPending && visible && version?.asset_id
                      ? "加载预览…"
                      : "暂无预览"}
            </small>
          </span>
        )}
        {file.kind === "folder" && (
          <span className="preview-folder-mark">
            <Folder size={16} />
          </span>
        )}
      </button>
      <div className="file-preview-caption">
        <button onClick={onOpen}>
          <strong>{name}</strong>
          <small>
            <span className="preview-page-number">{String(index + 1).padStart(2, "0")}</span>
            <span aria-hidden="true">·</span>
            <span>{file.kind === "folder"
              ? `${count || 0} 个文件`
              : detail.data && !detailDenied
                ? `${detail.data.sources.length} 个条目`
                : { image: "图片", text: "文本", attachment: "附件" }[
                    file.kind
                  ]}</span>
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
