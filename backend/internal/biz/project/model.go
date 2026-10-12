package project

import "time"

// Work owns the language pair and its one unnamed shared term base.
type Work struct {
	ID             int64
	TeamID         int64
	Name           string
	Description    string
	SourceLanguage string
	TargetLanguage string
	Version        int64
}

// Chapter contains public metadata only. Model extraction leases belong to automation.
// Required inherited values are values; optional original titles retain their absence.
type Chapter struct {
	ID              int64
	TeamID          int64
	ProjectSetID    int64
	Name            string
	Description     string
	SourceLanguage  string
	CollectionLabel string
	SourceTitle     *string
	TargetTitle     *string
	Tags            []string
	Status          string
	CreatedAt       time.Time
	Version         int64
}

type Target struct {
	ID           int64
	ProjectID    int64
	LanguageCode string
	Description  string
	Version      int64
}

type ChapterDetails struct {
	Chapter Chapter
	Work    Work
	Targets []Target
}

type RecentChapter struct {
	Chapter        Chapter
	ProjectSetName string
	LastEditedAt   time.Time
}

// Statistics describes current readable pages and drafts. Storage includes each
// referenced upload asset once, including retained file versions.
type Statistics struct {
	PageCount             int64
	SourceCount           int64
	TranslatedCount       int64
	SelectedCount         int64
	SourceCharacters      int64
	TranslationCharacters int64
	StorageBytes          int64
	UnmeasuredAssets      int64
}
