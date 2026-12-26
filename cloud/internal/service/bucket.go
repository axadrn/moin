package service

import (
	"context"
	"errors"
	"io"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
)

type Bucket struct {
	client  *s3.Client
	presign *s3.PresignClient
	name    string
}

func NewBucket(endpoint, name, accessKey, secretKey string) *Bucket {
	client := s3.New(s3.Options{
		Region:                     "auto",
		Credentials:                credentials.NewStaticCredentialsProvider(accessKey, secretKey, ""),
		BaseEndpoint:               aws.String(endpoint),
		UsePathStyle:               true,
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
	})
	return &Bucket{client: client, presign: s3.NewPresignClient(client), name: name}
}

const uploadWait = 15 * time.Minute

const downloadWait = 5 * time.Minute

func (b *Bucket) UploadURL(ctx context.Context, key string, size int64) (string, error) {
	request, err := b.presign.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(b.name),
		Key:           aws.String(key),
		ContentLength: aws.Int64(size),
		IfNoneMatch:   aws.String("*"),
	}, s3.WithPresignExpires(uploadWait))
	if err != nil {
		return "", err
	}
	return request.URL, nil
}

func (b *Bucket) DownloadURL(ctx context.Context, key string) (string, error) {
	request, err := b.presign.PresignGetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(b.name), Key: aws.String(key)}, s3.WithPresignExpires(downloadWait))
	if err != nil {
		return "", err
	}
	return request.URL, nil
}

var errMissing = errors.New("not in the bucket")

func (b *Bucket) Size(ctx context.Context, key string) (int64, error) {
	object, err := b.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(b.name), Key: aws.String(key)})
	if s3ErrorCode(err) == "NotFound" || s3ErrorCode(err) == "NoSuchKey" {
		return 0, errMissing
	}
	if err != nil {
		return 0, err
	}
	return aws.ToInt64(object.ContentLength), nil
}

var errLocked = errors.New("the bucket's lock still keeps it")

func (b *Bucket) Delete(ctx context.Context, key string) error {
	_, err := b.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(b.name), Key: aws.String(key)})
	if s3ErrorCode(err) == "ObjectLockedByBucketPolicy" {
		return errLocked
	}
	return err
}

func (b *Bucket) Put(ctx context.Context, key string, body io.ReadSeeker, size int64) error {
	_, err := b.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(b.name),
		Key:           aws.String(key),
		Body:          body,
		ContentLength: aws.Int64(size),
		IfNoneMatch:   aws.String("*"),
	})
	return err
}

func (b *Bucket) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	object, err := b.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(b.name),
		Key:    aws.String(key),
	})
	if s3ErrorCode(err) == "NotFound" || s3ErrorCode(err) == "NoSuchKey" {
		return nil, errMissing
	}
	if err != nil {
		return nil, err
	}
	return object.Body, nil
}

func (b *Bucket) List(ctx context.Context, prefix string) ([]string, error) {
	var keys []string
	pages := s3.NewListObjectsV2Paginator(b.client, &s3.ListObjectsV2Input{
		Bucket: aws.String(b.name),
		Prefix: aws.String(prefix),
	})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, object := range page.Contents {
			if key := aws.ToString(object.Key); key != "" {
				keys = append(keys, key)
			}
		}
	}
	slices.Sort(keys)
	return keys, nil
}

func s3ErrorCode(err error) string {
	var said smithy.APIError
	if errors.As(err, &said) {
		return said.ErrorCode()
	}
	return ""
}
