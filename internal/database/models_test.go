package database

import "testing"

func TestImageReferenceKeepsLocalTaggedReference(t *testing.T) {
	project := Project{ImageMode: ImageModeLocal, ImageRepo: "nginx:latest", ImageTag: "latest"}
	if got := project.ImageReference(); got != "nginx:latest" {
		t.Fatalf("ImageReference() = %q, want nginx:latest", got)
	}
}

func TestImageReferenceAppendsTagToRegistryPath(t *testing.T) {
	project := Project{ImageMode: ImageModeLocal, ImageRepo: "localhost:5000/team/app", ImageTag: "dev"}
	if got := project.ImageReference(); got != "localhost:5000/team/app:dev" {
		t.Fatalf("ImageReference() = %q, want localhost:5000/team/app:dev", got)
	}
}

func TestImageReferenceDoesNotDoubleTagImage(t *testing.T) {
	tests := []Project{
		{ImageMode: ImageModePull, ImageRepo: "nginx:1.27", ImageTag: "latest"},
		{ImageMode: ImageModeBuild, ImageRepo: "registry.example.com/team/app:20261206", ImageTag: "latest"},
		{ImageMode: ImageModeLocal, ImageRepo: "nginx@sha256:abcdef", ImageTag: "latest"},
	}
	for _, project := range tests {
		if got := project.ImageReference(); got != project.ImageRepo {
			t.Fatalf("ImageReference() = %q, want %q", got, project.ImageRepo)
		}
	}
}
