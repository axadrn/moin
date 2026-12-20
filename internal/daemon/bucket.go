package daemon

import (
	"context"
	"errors"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	"github.com/axadrn/moin/internal/build"
)

func s3Client(bucket *Bucket) *s3.Client {
	region, endpoint := bucket.Region, bucket.Endpoint
	if region == "" {
		region = "us-east-1"
	}
	if endpoint == "" {
		endpoint = "https://s3." + region + ".amazonaws.com"
	}
	return s3.New(s3.Options{Region: region, Credentials: credentials.NewStaticCredentialsProvider(bucket.AccessKey, bucket.SecretKey, ""), BaseEndpoint: aws.String(endpoint), UsePathStyle: bucket.Endpoint != ""})
}

const lockCheckText = build.Name + " writes this file to check whether the bucket is locked. In a locked bucket it stays until the lock ends.\n"

func checkBucket(ctx context.Context, config Config) (locked bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	bucket := config.Bucket
	client := s3Client(bucket)
	name := aws.String(bucket.Bucket)
	key := aws.String(strings.TrimLeft(path.Join(bucket.Path, config.Name, build.Name+"-lock-check"), "/"))
	put, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: name, Key: key, Body: strings.NewReader(lockCheckText)})
	if refused(err) {
		if _, there := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: name, Key: key}); there != nil {
			return false, err
		}
		fresh := aws.String(*key + "-" + time.Now().UTC().Format("20060102-150405"))
		if _, again := client.PutObject(ctx, &s3.PutObjectInput{Bucket: name, Key: fresh, Body: strings.NewReader(lockCheckText)}); again != nil {
			return false, err
		}
		return true, nil
	}
	if err != nil {
		return false, err
	}
	_, err = client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: name, Key: key, VersionId: put.VersionId})
	if !refused(err) {
		return false, err
	}
	if version := aws.ToString(put.VersionId); version != "" && version != "null" {
		return true, nil
	}
	_, err = client.PutObject(ctx, &s3.PutObjectInput{Bucket: name, Key: key, Body: strings.NewReader(lockCheckText)})
	if !refused(err) {
		return false, err
	}
	return true, nil
}

func refused(err error) bool {
	var answer smithy.APIError
	if errors.As(err, &answer) && slices.Contains([]string{"AccessDenied", "InvalidRequest", "ObjectLockedByBucketPolicy"}, answer.ErrorCode()) {
		return true
	}
	var response *smithyhttp.ResponseError
	return errors.As(err, &response) && (response.HTTPStatusCode() == http.StatusForbidden || response.HTTPStatusCode() == http.StatusConflict)
}
