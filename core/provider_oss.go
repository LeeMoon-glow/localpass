package core

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type ProviderOSS struct {
	client *s3.Client
	bucket string
	key    string
}

func (p *ProviderOSS) Authorize(syncConfig map[string]string) error {
	endpoint := syncConfig["endpoint"] // e.g., "https://oss-cn-hangzhou.aliyuncs.com"
	accessKey := syncConfig["accessKey"]
	secretKey := syncConfig["secretKey"]
	bucket := syncConfig["bucket"]
	region := syncConfig["region"]

	if endpoint == "" || accessKey == "" || secretKey == "" || bucket == "" {
		return fmt.Errorf("missing OSS configuration parameters")
	}
	if region == "" {
		region = "us-east-1" // Fallback region for custom endpoints
	}

	customResolver := aws.EndpointResolverWithOptionsFunc(func(service, r string, options ...interface{}) (aws.Endpoint, error) {
		return aws.Endpoint{
			URL:           endpoint,
			SigningRegion: region,
		}, nil
	})

	cfg, err := config.LoadDefaultConfig(context.TODO(),
		config.WithRegion(region),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(accessKey, secretKey, "")),
		config.WithEndpointResolverWithOptions(customResolver),
	)
	if err != nil {
		return err
	}

	p.client = s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.UsePathStyle = true // Often needed for MinIO or custom OSS
	})
	p.bucket = bucket
	p.key = "localpass/data.vault" // Store at a fixed path in the bucket
	
	return nil
}

func (p *ProviderOSS) UploadVault(vaultData []byte) error {
	_, err := p.client.PutObject(context.TODO(), &s3.PutObjectInput{
		Bucket: aws.String(p.bucket),
		Key:    aws.String(p.key),
		Body:   bytes.NewReader(vaultData),
	})
	return err
}

func (p *ProviderOSS) DownloadVault() ([]byte, error) {
	resp, err := p.client.GetObject(context.TODO(), &s3.GetObjectInput{
		Bucket: aws.String(p.bucket),
		Key:    aws.String(p.key),
	})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	
	return io.ReadAll(resp.Body)
}

func (p *ProviderOSS) GetLastModified() (time.Time, error) {
	resp, err := p.client.HeadObject(context.TODO(), &s3.HeadObjectInput{
		Bucket: aws.String(p.bucket),
		Key:    aws.String(p.key),
	})
	if err != nil {
		return time.Time{}, err
	}
	if resp.LastModified != nil {
		return *resp.LastModified, nil
	}
	return time.Time{}, fmt.Errorf("LastModified not found")
}

func (p *ProviderOSS) GetFileInfo() (*RemoteFileInfo, error) {
	resp, err := p.client.HeadObject(context.TODO(), &s3.HeadObjectInput{
		Bucket: aws.String(p.bucket),
		Key:    aws.String(p.key),
	})
	if err != nil {
		return nil, err
	}
	
	size := int64(0)
	if resp.ContentLength != nil {
		size = *resp.ContentLength
	}
	
	lastModified := ""
	if resp.LastModified != nil {
		lastModified = resp.LastModified.Format(time.RFC3339)
	}

	return &RemoteFileInfo{
		Size:         size,
		LastModified: lastModified,
		WebURL:       "", // OSS usually doesn't have a direct web preview link unless public
	}, nil
}

func (p *ProviderOSS) GetUserInfo() (string, error) {
	return "S3/OSS User", nil
}
