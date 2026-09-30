// Package deploy contains the reviewed, fixed installation inputs shipped with Panel.
package deploy

import _ "embed"

//go:embed vm/install-restricted-docker-broker.sh
var RestrictedDockerBrokerInstaller string

//go:embed systemd/server-panel-docker-broker.service
var RestrictedDockerBrokerUnit string
