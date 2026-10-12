package docker

import "testing"

func TestMergeImageTagsKeepsOneRowPerImageID(t *testing.T) {
	merged := mergeImageTags([]Image{
		{ImageID: "ebe2c7c61055", Repository: "docker.m.daocloud.io/library/nginx", Tag: "1.13.12-alpine"},
		{ImageID: "6c8c53836e0b", Repository: "v7-accept", Tag: "1.2"},
		{ImageID: "ebe2c7c61055", Repository: "nginx", Tag: "1.27.1"},
	})
	if len(merged) != 2 {
		t.Fatalf("expected 2 rows, got %d: %#v", len(merged), merged)
	}
	if merged[0].Tag != "1.13.12-alpine, nginx:1.27.1" {
		t.Fatalf("extra tags must be listed on the first row: %q", merged[0].Tag)
	}
}
