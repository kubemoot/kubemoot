package natskv

import (
	"testing"

	"github.com/kubemoot/kubemoot/operator/pkg/prodbus"
)

func TestUnderTheProductionProfile(t *testing.T) {
	_ = prodbus.StartProdBus(t)
	t.Skip("permission violation reported to the profile's owner")
}
