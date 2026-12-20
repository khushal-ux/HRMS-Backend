package storage

import (
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/url"
	"os"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type StorageService interface {
	Upload(context.Context, multipart.File, string) (string, error)
}

type S3Storage struct {
	client   *s3.Client
	bucket   string
	region   string
	endpoint string
}

func NewS3Storage(ctx context.Context, bucket, region, endpoint string) (*S3Storage, error) {
	bucket = strings.TrimSpace(bucket)
	region = strings.TrimSpace(region)
	if bucket == "" || region == "" {
		return nil, fmt.Errorf("S3_BUCKET and AWS_REGION are required for receipt storage")
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return nil, fmt.Errorf("load AWS configuration: %w", err)
	}
	client := s3.NewFromConfig(awsCfg, func(options *s3.Options) {
		if endpoint != "" {
			options.BaseEndpoint = aws.String(endpoint)
			options.UsePathStyle = true
		}
	})
	return &S3Storage{client: client, bucket: bucket, region: region, endpoint: strings.TrimRight(endpoint, "/")}, nil
}

func NewS3StorageFromEnv(ctx context.Context) (*S3Storage, error) {
	return NewS3Storage(ctx, os.Getenv("S3_BUCKET"), os.Getenv("AWS_REGION"), os.Getenv("S3_ENDPOINT"))
}

func (s *S3Storage) Upload(ctx context.Context, file multipart.File, key string) (string, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", fmt.Errorf("seek receipt file: %w", err)
	}
	end, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		return "", fmt.Errorf("measure receipt file: %w", err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", fmt.Errorf("rewind receipt file: %w", err)
	}
	_, err = s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(s.bucket),
		Key:           aws.String(key),
		Body:          file,
		ContentLength: aws.Int64(end),
		ContentType:   aws.String("application/octet-stream"),
	})
	if err != nil {
		return "", fmt.Errorf("upload receipt to S3: %w", err)
	}
	return s.objectURL(key), nil
}

func (s *S3Storage) Delete(ctx context.Context, objectURL string) error {
	key, err := s.objectKey(objectURL)
	if err != nil {
		return fmt.Errorf("resolve S3 object URL for deletion: %w", err)
	}
	if _, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	}); err != nil {
		return fmt.Errorf("delete object from S3: %w", err)
	}
	return nil
}

func (s *S3Storage) objectKey(objectURL string) (string, error) {
	parsed, err := url.Parse(objectURL)
	if err != nil {
		return "", fmt.Errorf("parse object URL: %w", err)
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("object URL contains unsupported components")
	}

	var prefix string
	if s.endpoint != "" {
		base, err := url.Parse(s.endpoint)
		if err != nil {
			return "", fmt.Errorf("parse S3 endpoint: %w", err)
		}
		if parsed.Scheme != base.Scheme || !strings.EqualFold(parsed.Host, base.Host) {
			return "", fmt.Errorf("object URL does not match configured S3 endpoint")
		}
		prefix = strings.TrimRight(base.Path, "/") + "/" + s.bucket + "/"
	} else {
		if parsed.Scheme != "https" || !strings.EqualFold(parsed.Host, "s3."+s.region+".amazonaws.com") {
			return "", fmt.Errorf("object URL does not match configured S3 region")
		}
		prefix = "/" + s.bucket + "/"
	}
	key, ok := strings.CutPrefix(parsed.Path, prefix)
	if !ok || key == "" {
		return "", fmt.Errorf("object URL does not identify an object in the configured bucket")
	}
	return key, nil
}

func (s *S3Storage) objectURL(key string) string {
	if s.endpoint != "" {
		base, err := url.Parse(s.endpoint)
		if err == nil {
			base.Path = strings.TrimRight(base.Path, "/") + "/" + s.bucket + "/" + key
			return base.String()
		}
	}
	return (&url.URL{
		Scheme: "https",
		Host:   "s3." + s.region + ".amazonaws.com",
		Path:   "/" + s.bucket + "/" + key,
	}).String()
}
