package mediapurposes

import (
	"os"
	"testing"

	"wf/backend/internal/platform/testkit/dbtest"
)

// Пакет с базой (живой путь фото поля на S3): умолчание -parallel и уборка клонов — dbtest.Main.
func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }
