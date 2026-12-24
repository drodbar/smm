package client

import "time"

type SecretInfo struct {
	Name       string
	FullPath   SecretRef
	CreateTime time.Time
	Metadata   []MetadataSection
}

// MetadataSection is one titled group of provider metadata (GCP labels, AWS
// tags, ...), named by the adapter and shown as-is.
type MetadataSection struct {
	Title   string
	Entries map[string]string
}

func labelsAndAnnotations(labels, annotations map[string]string) []MetadataSection {
	return []MetadataSection{
		{Title: "Labels", Entries: labels},
		{Title: "Annotations", Entries: annotations},
	}
}
