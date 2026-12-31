// Package files stores documents. Browsers upload straight to storage with a
// short-lived link, so large files never pass through our services.
package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/google/uuid"
)

const (
	linkLife = 15 * time.Minute // for sending a file
	openLife = time.Minute      // for opening one
)

// Key is where a document lives. Every path starts with the firm and matter.
func Key(firm, matter, document uuid.UUID, part string) string {
	return fmt.Sprintf("%s/%s/%s/%s", firm, matter, document, part)
}

type Store struct {
	api    *s3.Client
	signer *s3.PresignClient
	// Uploads land in Quarantine. Only checked files reach Documents.
	Quarantine, Documents string
}

type Config struct{ Endpoint, Region, AccessKey, SecretKey, Quarantine, Documents string }

// New uses fixed keys when they are given (local only) and otherwise the
// service's own AWS identity.
func New(base aws.Config, c Config) *Store {
	api := s3.NewFromConfig(base, func(o *s3.Options) {
		o.Region = c.Region
		if c.Endpoint != "" {
			o.BaseEndpoint, o.UsePathStyle = aws.String(c.Endpoint), true
		}
		if c.AccessKey != "" {
			o.Credentials = credentials.NewStaticCredentialsProvider(c.AccessKey, c.SecretKey, "")
		}
	})
	return &Store{api: api, signer: s3.NewPresignClient(api), Quarantine: c.Quarantine, Documents: c.Documents}
}

// UploadURL allows one upload of exactly this size to this place.
func (s *Store) UploadURL(ctx context.Context, key string, size int64) (string, error) {
	r, err := s.signer.PresignPutObject(ctx, &s3.PutObjectInput{Bucket: &s.Quarantine, Key: &key, ContentLength: &size}, s3.WithPresignExpires(linkLife))
	if err != nil {
		return "", err
	}
	return r.URL, nil
}

// DropURL allows one of our own services to put one file in quarantine, when its size
// is not known yet. It is never given to a browser.
func (s *Store) DropURL(ctx context.Context, key string) (string, error) {
	r, err := s.signer.PresignPutObject(ctx, &s3.PutObjectInput{Bucket: &s.Quarantine, Key: &key}, s3.WithPresignExpires(linkLife))
	if err != nil {
		return "", err
	}
	return r.URL, nil
}

// OpenURL lets a browser fetch one checked file for a minute. Opened by itself it
// is saved and never shown, so nothing inside a file can run as a page.
func (s *Store) OpenURL(ctx context.Context, key string) (string, error) {
	r, err := s.signer.PresignGetObject(ctx, &s3.GetObjectInput{Bucket: &s.Documents, Key: &key, ResponseCacheControl: aws.String("no-store"),
		ResponseContentType: aws.String("application/octet-stream"), ResponseContentDisposition: aws.String("attachment")}, s3.WithPresignExpires(openLife))
	if err != nil {
		return "", err
	}
	return r.URL, nil
}

var ErrTooLarge = errors.New("files: larger than allowed")

func (s *Store) Get(ctx context.Context, bucket, key string, limit int64) ([]byte, error) {
	r, err := s.api.GetObject(ctx, &s3.GetObjectInput{Bucket: &bucket, Key: &key})
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err == nil && int64(len(b)) > limit {
		return nil, ErrTooLarge
	}
	return b, err
}

func (s *Store) Put(ctx context.Context, bucket, key string, body io.ReadSeeker) error {
	_, err := s.api.PutObject(ctx, &s3.PutObjectInput{Bucket: &bucket, Key: &key, Body: body})
	return err
}

func (s *Store) Delete(ctx context.Context, bucket, key string) error {
	_, err := s.api.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &bucket, Key: &key})
	return err
}

// Erase removes everything under a prefix in both buckets, with every older
// version, and says how many it found. With countOnly nothing is removed. The
// prefix must name a firm and a matter, so a mistake cannot empty a bucket.
func (s *Store) Erase(ctx context.Context, firm, matter uuid.UUID, document *uuid.UUID, countOnly bool) (found int64, err error) {
	if firm == uuid.Nil || matter == uuid.Nil || document != nil && *document == uuid.Nil {
		return 0, errors.New("files: say which firm and matter")
	}
	prefix := fmt.Sprintf("%s/%s/", firm, matter)
	if document != nil {
		prefix += document.String() + "/"
	}
	for _, bucket := range []string{s.Quarantine, s.Documents} {
		pages := s3.NewListObjectVersionsPaginator(s.api, &s3.ListObjectVersionsInput{Bucket: &bucket, Prefix: &prefix})
		for pages.HasMorePages() {
			page, err := pages.NextPage(ctx)
			if err != nil {
				return found, err
			}
			var all []types.ObjectIdentifier
			for _, v := range page.Versions {
				all = append(all, types.ObjectIdentifier{Key: v.Key, VersionId: v.VersionId})
			}
			for _, v := range page.DeleteMarkers {
				all = append(all, types.ObjectIdentifier{Key: v.Key, VersionId: v.VersionId})
			}
			found += int64(len(all))
			if countOnly || len(all) == 0 {
				continue
			}
			out, err := s.api.DeleteObjects(ctx, &s3.DeleteObjectsInput{Bucket: &bucket, Delete: &types.Delete{Objects: all, Quiet: aws.Bool(true)}})
			if err != nil {
				return found, err
			}
			if len(out.Errors) > 0 {
				return found, fmt.Errorf("files: %d could not be erased", len(out.Errors))
			}
		}
	}
	return found, nil
}
