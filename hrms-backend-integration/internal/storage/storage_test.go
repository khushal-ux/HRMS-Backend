package storage

import "testing"

func TestS3StorageObjectKeyRestrictsBucketAndEndpoint(t *testing.T) {
	tests := []struct {
		name      string
		storage   S3Storage
		objectURL string
		wantKey   string
		wantErr   bool
	}{
		{
			name:      "configured endpoint",
			storage:   S3Storage{bucket: "hrms-docs", endpoint: "https://objects.example.test/proxy"},
			objectURL: "https://objects.example.test/proxy/hrms-docs/documents/employee/file",
			wantKey:   "documents/employee/file",
		},
		{
			name:      "configured AWS region",
			storage:   S3Storage{bucket: "hrms-docs", region: "ap-south-1"},
			objectURL: "https://s3.ap-south-1.amazonaws.com/hrms-docs/documents/employee/file",
			wantKey:   "documents/employee/file",
		},
		{
			name:      "foreign host",
			storage:   S3Storage{bucket: "hrms-docs", region: "ap-south-1"},
			objectURL: "https://attacker.example/hrms-docs/documents/employee/file",
			wantErr:   true,
		},
		{
			name:      "foreign bucket",
			storage:   S3Storage{bucket: "hrms-docs", region: "ap-south-1"},
			objectURL: "https://s3.ap-south-1.amazonaws.com/other-bucket/documents/employee/file",
			wantErr:   true,
		},
		{
			name:      "query string",
			storage:   S3Storage{bucket: "hrms-docs", region: "ap-south-1"},
			objectURL: "https://s3.ap-south-1.amazonaws.com/hrms-docs/documents/employee/file?signature=bad",
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.storage.objectKey(tt.objectURL)
			if (err != nil) != tt.wantErr {
				t.Fatalf("objectKey() error = %v, wantErr %t", err, tt.wantErr)
			}
			if !tt.wantErr && got != tt.wantKey {
				t.Fatalf("objectKey() = %q, want %q", got, tt.wantKey)
			}
		})
	}
}
