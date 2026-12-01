package identity_test

import (
	"os"
	"testing"

	"wf/backend/internal/platform/testkit/dbtest"
)

// Пакет с базой (TestResolveNickname): умолчание -parallel и уборка общих клонов — dbtest.Main.
func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }
