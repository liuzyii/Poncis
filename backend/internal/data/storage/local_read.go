package storage

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"path"
	"strconv"
	"time"

	"poncis/backend/internal/biz"
	"poncis/backend/internal/biz/delivery"
)

// Local read URLs are short-lived capabilities, issued after asset authorization.
func (s *LocalStore) signature(q url.Values) string {
	hash := hmac.New(sha256.New, []byte(s.secret))
	hash.Write([]byte("poncis-local-read\n" + q.Encode()))
	return hex.EncodeToString(hash.Sum(nil))
}

// A cover request serves the original; the local adapter does not transform images.
func (s *LocalStore) SignRead(ctx context.Context, ref delivery.ObjectRef, opt delivery.ReadOptions) (delivery.SignedURL, error) {
	if err := ctx.Err(); err != nil {
		return delivery.SignedURL{}, err
	}
	if err := localPath(ref); err != nil {
		return delivery.SignedURL{}, err
	}
	if opt.TTL <= 0 || opt.TTL > time.Hour {
		return delivery.SignedURL{}, &biz.Error{Code: biz.CodeInvalid, Message: "Invalid URL TTL"}
	}
	expires := time.Now().UTC().Add(opt.TTL).Truncate(time.Second)
	q := url.Values{"path": {ref.Path}, "expires": {strconv.FormatInt(expires.Unix(), 10)}}
	if opt.DownloadName != "" {
		q.Set("download", opt.DownloadName)
	}
	q.Set("signature", s.signature(q))
	return delivery.SignedURL{URL: s.readURL + "?" + q.Encode(), ExpiresAt: expires}, nil
}

func (s *LocalStore) readQuery(token string) (url.Values, error) {
	query, err := url.ParseQuery(token)
	if err != nil {
		return nil, &biz.Error{Code: biz.CodeForbidden, Message: "Invalid signed URL"}
	}
	q := make(url.Values, len(query))
	for key, values := range query {
		if len(values) != 1 || (key != "path" && key != "expires" && key != "download" && key != "signature") {
			return nil, &biz.Error{Code: biz.CodeForbidden, Message: "Invalid signed URL"}
		}
		if key != "signature" {
			q[key] = values
		}
	}
	expires, err := strconv.ParseInt(q.Get("expires"), 10, 64)
	if err != nil || expires <= time.Now().Unix() || !hmac.Equal([]byte(query.Get("signature")), []byte(s.signature(q))) {
		return nil, &biz.Error{Code: biz.CodeForbidden, Message: "Signed URL expired or invalid"}
	}
	return q, nil
}

func (s *LocalStore) OpenSigned(ctx context.Context, token string) (delivery.SignedObject, error) {
	q, err := s.readQuery(token)
	if err != nil {
		return delivery.SignedObject{}, err
	}
	f, err := s.open(ctx, delivery.ObjectRef{Path: q.Get("path")})
	if err != nil {
		return delivery.SignedObject{}, &biz.Error{Code: biz.CodeNotFound, Message: "Object not found", Cause: err}
	}
	contentType, err := f.contentType()
	if err != nil {
		f.Close()
		return delivery.SignedObject{}, err
	}
	return delivery.SignedObject{Body: f, Name: path.Base(q.Get("path")), DownloadName: q.Get("download"), ContentType: contentType, ModifiedAt: f.info.ModTime()}, nil
}
