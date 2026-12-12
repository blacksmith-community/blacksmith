package broker_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"blacksmith/internal/bosh"
	"blacksmith/internal/broker"
	"blacksmith/internal/config"
	"blacksmith/internal/services"
	internalVault "blacksmith/internal/vault"
	"blacksmith/pkg/testutil"
	"blacksmith/shield"

	"github.com/fivetwenty-io/osbapi/v2/pkg/osbapi"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// A plan's limit counts the instances it already has. The instance being
// provisioned is recorded in the index before the limit is checked, so it
// must not count against its own limit: a plan with `limit: 1` and no
// instances takes one instance, not none.
var _ = Describe("A plan's limit", func() {
	const (
		serviceID = "valkey"
		planID    = "standalone"
	)

	var (
		ctx            context.Context
		stopService    context.CancelFunc
		director       *testutil.ScriptedBOSHDirector
		vaultClient    *internalVault.Vault
		brokerInstance *broker.Broker
		plans          map[string]services.Plan
		request        osbapi.ProvisionRequest
		dir            string
	)

	newBroker := func(vault *internalVault.Vault) *broker.Broker {
		serviceCtx, cancel := context.WithCancel(context.Background())

		previous := stopService
		stopService = func() {
			cancel()

			if previous != nil {
				previous()
			}
		}

		return &broker.Broker{
			Plans:          plans,
			BOSH:           director,
			Vault:          vault,
			Shield:         &shield.NoopClient{},
			Config:         &config.Config{},
			InstanceLocks:  make(map[string]*sync.Mutex),
			ServiceContext: serviceCtx,
		}
	}

	instanceID := func(suffix string) string {
		return fmt.Sprintf("limit-%s-%d", suffix, time.Now().UnixNano())
	}

	BeforeEach(func() {
		ctx = context.Background()
		stopService = nil

		request = osbapi.ProvisionRequest{
			ServiceID:        serviceID,
			PlanID:           planID,
			OrganizationGUID: "org-guid",
			SpaceGUID:        "space-guid",
		}

		director = testutil.NewScriptedBOSHDirector()
		director.GetInfoFn = func() (*bosh.Info, error) { return &bosh.Info{UUID: "director-uuid"}, nil }
		director.GetReleasesFn = func() ([]bosh.Release, error) { return []bosh.Release{}, nil }
		director.CreateDeploymentFn = func(string) (*bosh.Task, error) {
			return &bosh.Task{ID: 601, State: "processing", Description: "create deployment"}, nil
		}
		director.WaitForTaskFn = func(taskID int) (*bosh.Task, error) {
			return &bosh.Task{ID: taskID, State: "done"}, nil
		}
		// No deployment exists until one is created, so a provision is not
		// refused for a name another instance claims.
		director.GetDeploymentFn = func(name string) (*bosh.DeploymentDetail, error) {
			return deploymentNotFound(name)
		}
		director.GetEventsFn = func(string) ([]bosh.Event, error) { return nil, nil }

		var err error

		dir, err = os.MkdirTemp("", "blacksmith-plan-limit")
		Expect(err).ToNot(HaveOccurred())

		initScript := filepath.Join(dir, "init")
		Expect(os.WriteFile(initScript, []byte("#!/bin/bash\nexit 0\n"), 0o600)).To(Succeed())

		plans = map[string]services.Plan{
			serviceID + "/" + planID: {
				ID:             planID,
				Name:           planID,
				Type:           "valkey",
				Limit:          1,
				InitScriptPath: initScript,
				Manifest: map[string]interface{}{
					"name":            "placeholder",
					"instance_groups": []interface{}{},
				},
				Service: &services.Service{ID: serviceID, Name: serviceID},
			},
		}

		vaultClient = internalVault.New(suite.vault.Addr, suite.vault.RootToken, true)
		brokerInstance = newBroker(vaultClient)
	})

	AfterEach(func() {
		if stopService != nil {
			stopBrokerGoroutines(stopService)
		}

		_ = os.RemoveAll(dir)
	})

	It("takes the one instance a plan with limit 1 allows", func() {
		id := instanceID("first")

		defer func() { _ = vaultClient.Index(ctx, id, nil) }()

		_, _, err := brokerInstance.Provision(ctx, id, request, true)
		Expect(err).ToNot(HaveOccurred())
	})

	It("refuses a second instance once the plan has its one", func() {
		first, second := instanceID("first"), instanceID("second")

		defer func() {
			_ = vaultClient.Index(ctx, first, nil)
			_ = vaultClient.Index(ctx, second, nil)
		}()

		_, _, err := brokerInstance.Provision(ctx, first, request, true)
		Expect(err).ToNot(HaveOccurred())

		_, _, err = brokerInstance.Provision(ctx, second, request, true)
		Expect(err).To(MatchError(osbapi.ErrPlanQuotaExceeded))
	})
})
