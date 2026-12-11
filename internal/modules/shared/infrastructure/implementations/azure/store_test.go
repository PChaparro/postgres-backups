package azure

import (
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/container"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/ptr"
)

func TestIsHierarchicalNamespaceDirectory(t *testing.T) {
	tests := []struct {
		name string
		item *container.BlobItem
		want bool
	}{
		{name: "nil item", item: nil},
		{name: "regular blob", item: &container.BlobItem{Name: ptr.To("list/1")}},
		{
			name: "hns folder metadata",
			item: &container.BlobItem{
				Metadata: map[string]*string{"hdi_isfolder": ptr.To("true")},
			},
			want: true,
		},
		{
			name: "hns folder metadata is case insensitive",
			item: &container.BlobItem{
				Metadata: map[string]*string{"HDI_ISFOLDER": ptr.To("TRUE")},
			},
			want: true,
		},
		{
			name: "hns folder resource type",
			item: &container.BlobItem{
				Properties: &container.BlobProperties{ResourceType: ptr.To("directory")},
			},
			want: true,
		},
		{
			name: "hns folder metadata false",
			item: &container.BlobItem{
				Metadata: map[string]*string{"hdi_isfolder": ptr.To("false")},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isHierarchicalNamespaceDirectory(test.item); got != test.want {
				t.Fatalf("isHierarchicalNamespaceDirectory() = %t, want %t", got, test.want)
			}
		})
	}
}

func TestConfigServiceURL(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want string
	}{
		{
			name: "derives public endpoint",
			cfg:  Config{AccountName: "backups"},
			want: "https://backups.blob.core.windows.net",
		},
		{
			name: "uses configured endpoint",
			cfg: Config{
				AccountName:  "backups",
				BlobEndpoint: " http://127.0.0.1:10000/devstoreaccount1/ ",
			},
			want: "http://127.0.0.1:10000/devstoreaccount1",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := test.cfg.serviceURL(); got != test.want {
				t.Fatalf("serviceURL() = %q, want %q", got, test.want)
			}
		})
	}
}
