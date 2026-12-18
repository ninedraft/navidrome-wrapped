package ingest

import "time"

func ValidateUploadForTest(data []byte, now time.Time) error {
	var upload reportUpload
	if err := upload.decode(data); err != nil {
		return err
	}
	return upload.validate(now)
}

func NormalizeCoverForTest(input string) ([]byte, string) {
	if cover := normalizeCover(input); cover != nil {
		return cover.data, cover.mimeType
	}
	return nil, ""
}
