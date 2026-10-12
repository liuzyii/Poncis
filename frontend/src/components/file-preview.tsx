import { useEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  FileImage,
  FileText,
  Folder,
  ImageOff,
  MoreHorizontal,
} from "lucide-react";
import { api, ApiError } from "../lib/api";
import type { FileDetail, ProjectFile, SignedURL } from "../lib/types";
import { Button } from "./ui";

export function FilePreview({
  file,
  coverFileId,
  index,
  onOpen,
  onManage,
  count,
}: {
  file: ProjectFile;
  coverFileId?: string;
  index: number;
  onOpen: () => void;
  onManage?: () => void;
  count?: number;
}) {
  const ref = useRef<HTMLDivElement>(null),
    [visible, setVisible] = useState(false),
    [failed, setFailed] = useState(false),
    [ratio, setRatio] = useState(2 / 3);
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
  });
  const version = detail.data?.versions.find(
    (v) => v.id === detail.data?.file.active_version_id,
  );
  const detailDenied = detail.error instanceof ApiError && [401, 403, 404].includes(detail.error.status);
  const image = useQuery({
    queryKey: ["asset-url", version?.asset_id, "cover"],
    queryFn: ({ signal }) =>
      api<SignedURL>(`/assets/${version?.asset_id}/access?variant=cover`, { signal }),
    enabled: visible && !!version?.asset_id && !detailDenied,
    refetchInterval: (q) =>
      visible && q.state.data
        ? Math.max(
            10000,
            new Date(q.state.data.expires_at).getTime() - Date.now() - 30000,
          )
        : false,
  });
  const denied = detailDenied || (image.error instanceof ApiError && [401, 403, 404].includes(image.error.status));
  useEffect(() => setFailed(false), [image.data?.url]);
  return (
    <div ref={ref} className="file-preview-card">
      <button
        className="file-preview-image"
        style={{ aspectRatio: ratio }}
        onClick={onOpen}
        aria-label={`打开 ${file.name}`}
      >
        {image.data && !failed && !denied ? (
          <img
            src={image.data.url}
            alt={file.name}
            loading="lazy"
            decoding="async"
            onError={() => setFailed(true)}
            onLoad={(e) => {
              const { naturalWidth, naturalHeight } = e.currentTarget;
              if (naturalWidth && naturalHeight)
                setRatio(naturalWidth / naturalHeight);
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
          <strong>{file.name}</strong>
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
        {onManage && (
          <Button
            size="icon"
            variant="ghost"
            aria-label={`管理 ${file.name}`}
            onClick={onManage}
          >
            <MoreHorizontal size={17} />
          </Button>
        )}
      </div>
    </div>
  );
}
