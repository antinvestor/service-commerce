// Copyright 2023-2026 Ant Investor Ltd
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package tests

import (
	"context"
	"fmt"
	"net/url"
	"testing"

	"github.com/pitabwire/frame/v3"
	"github.com/pitabwire/frame/v3/config"
	"github.com/pitabwire/frame/v3/datastore"
	"github.com/pitabwire/frame/v3/datastore/pool"
	"github.com/pitabwire/frame/v3/frametests"
	"github.com/pitabwire/frame/v3/frametests/definition"
	"github.com/pitabwire/frame/v3/frametests/deps/testpostgres"
	"github.com/pitabwire/frame/v3/security"
	"github.com/pitabwire/util"
	"github.com/stretchr/testify/require"

	aconfig "github.com/antinvestor/service-commerce/apps/default/config"
	"github.com/antinvestor/service-commerce/apps/default/service/authz"
	"github.com/antinvestor/service-commerce/apps/default/service/repository"
	"github.com/antinvestor/service-commerce/apps/default/tests/testketo"
	"github.com/antinvestor/service-commerce/pkg/dbrole"
)

const PostgresqlDBImage = "postgres:latest"

const (
	DefaultRandomStringLength = 8
)

// Tenancy a fail-closed service binds CreateService's context to.
const (
	FailClosedTenantID = "tenant-failclosed"
	// FailClosedPartitionID is an xid, as partition ids are, so ids the
	// payment chart derives from it (pkg/paymentchart) are valid.
	FailClosedPartitionID = "c0mmercefai1c1osed00"
	FailClosedProfileID   = "profile-failclosed"
)

type CommerceBaseTestSuite struct {
	frametests.FrameBaseTestSuite
	AuthzMiddleware authz.Middleware
	// FailClosed runs each service as production does: once migrated,
	// dbrole.FailClosed refuses a query that names no tenant, and
	// CreateService returns a context carrying FailClosedTenantID claims,
	// as an authenticated request does. Background work started by the
	// service keeps the unclaimed service context, so a path that loses
	// its tenancy fails here as it would in production.
	FailClosed   bool
	ketoReadURI  string
	ketoWriteURI string
}

func initResources(_ context.Context) []definition.TestResource {
	pg := testpostgres.NewWithOpts("service_commerce", definition.WithUserName("ant"))
	keto := testketo.NewWithOpts(
		definition.WithDependancies(pg),
		definition.WithEnableLogging(true),
	)
	return []definition.TestResource{pg, keto}
}

func (bs *CommerceBaseTestSuite) SetupSuite() {
	bs.InitResourceFunc = initResources
	bs.FrameBaseTestSuite.SetupSuite()

	ctx := bs.T().Context()

	// Find Keto dependency and extract read/write URIs
	var ketoDep definition.DependancyConn
	for _, res := range bs.Resources() {
		if res.Name() == testketo.ImageName {
			ketoDep = res
			break
		}
	}
	bs.Require().NotNil(ketoDep, "keto dependency should be available")

	// Write API: default port (4467/tcp, first in port list)
	writeURL, err := url.Parse(string(ketoDep.GetDS(ctx)))
	bs.Require().NoError(err)
	bs.ketoWriteURI = writeURL.Host

	// Read API: port 4466/tcp (second in port list)
	readPort, err := ketoDep.PortMapping(ctx, "4466/tcp")
	bs.Require().NoError(err)
	bs.ketoReadURI = fmt.Sprintf("%s:%s", writeURL.Hostname(), readPort)
}

func (bs *CommerceBaseTestSuite) CreateService(
	t *testing.T,
	depOpts *definition.DependencyOption,
) (context.Context, *frame.Service) {
	return bs.createService(t, depOpts, "")
}

// CreateServiceWithLaggingReplica is CreateService with a read replica that
// has the schema but never receives a write, so a read routed to it sees
// none of the test's data.
func (bs *CommerceBaseTestSuite) CreateServiceWithLaggingReplica(
	t *testing.T,
	depOpts *definition.DependencyOption,
) (context.Context, *frame.Service) {
	res := depOpts.ByIsDatabase(t.Context())
	replicaDS, cleanup, err := res.GetRandomisedDS(t.Context(), depOpts.Prefix()+"_replica")
	require.NoError(t, err)
	t.Cleanup(func() { cleanup(t.Context()) })

	// Give the replica the schema, then let it fall behind for good.
	_, schema := bs.createServiceOn(t, replicaDS.String(), "")
	schema.Stop(context.Background())
	return bs.createService(t, depOpts, replicaDS.String())
}

func (bs *CommerceBaseTestSuite) createService(
	t *testing.T,
	depOpts *definition.DependencyOption,
	replicaDS string,
) (context.Context, *frame.Service) {
	res := depOpts.ByIsDatabase(t.Context())
	testDS, cleanup, err0 := res.GetRandomisedDS(t.Context(), depOpts.Prefix())
	require.NoError(t, err0)

	t.Cleanup(func() {
		cleanup(t.Context())
	})
	return bs.createServiceOn(t, testDS.String(), replicaDS)
}

func (bs *CommerceBaseTestSuite) createServiceOn(
	t *testing.T,
	primaryDS, replicaDS string,
) (context.Context, *frame.Service) {
	t.Setenv("OTEL_TRACES_EXPORTER", "none")

	cfg, err := config.FromEnv[aconfig.CommerceConfig]()
	require.NoError(t, err)

	cfg.LogLevel = "debug"
	cfg.RunServiceSecurely = false
	cfg.ServerPort = ""
	cfg.DatabaseMigrate = true
	cfg.DatabaseTraceQueries = true
	cfg.DatabaseMaxOpenConnections = 2
	cfg.DatabaseMaxIdleConnections = 0

	cfg.DatabasePrimaryURL = []string{primaryDS}
	cfg.DatabaseReplicaURL = []string{}
	if replicaDS != "" {
		cfg.DatabaseReplicaURL = []string{replicaDS}
	}

	// Configure real Keto authorizer URIs
	cfg.AuthorizationServiceReadURI = bs.ketoReadURI
	cfg.AuthorizationServiceWriteURI = bs.ketoWriteURI

	ctx, svc := frame.NewServiceWithContext(t.Context(), frame.WithName("commerce tests"),
		frame.WithConfig(&cfg),
		frame.WithDatastore(pool.WithTraceConfig(&cfg)),
		frametests.WithNoopDriver())

	// Use real Keto authorizer via SecurityManager
	sm := svc.SecurityManager()
	bs.AuthzMiddleware = authz.NewMiddleware(sm.GetAuthorizer(ctx))

	svc.Init(ctx)

	err = repository.Migrate(ctx, svc.DatastoreManager(), "../../migrations/0001")
	require.NoError(t, err)
	svc.DatastoreManager().RemovePool(ctx, datastore.DefaultMigrationPoolName)

	if bs.FailClosed {
		require.NoError(t, dbrole.FailClosed(svc))
	}

	err = svc.Run(ctx, "")
	require.NoError(t, err)

	t.Cleanup(func() {
		bgCtx := context.Background()
		svc.Stop(bgCtx)
		svc.DatastoreManager().Close(bgCtx)
	})

	if bs.FailClosed {
		ctx = bs.WithAuthClaims(ctx, FailClosedTenantID, FailClosedPartitionID, FailClosedProfileID)
	}
	return ctx, svc
}

func (bs *CommerceBaseTestSuite) TearDownSuite() {
	bs.FrameBaseTestSuite.TearDownSuite()
}

// WithTestDependancies creates subtests with each known DependencyOption.
func (bs *CommerceBaseTestSuite) WithTestDependancies(
	t *testing.T,
	testFn func(t *testing.T, dep *definition.DependencyOption),
) {
	options := []*definition.DependencyOption{
		definition.NewDependancyOption(
			"default",
			util.RandomAlphaNumericString(DefaultRandomStringLength),
			bs.Resources(),
		),
	}

	frametests.WithTestDependencies(t, options, testFn)
}

// WithAuthClaims adds authentication claims to a context for testing.
func (bs *CommerceBaseTestSuite) WithAuthClaims(
	ctx context.Context,
	tenantID, partitionID, profileID string,
) context.Context {
	claims := &security.AuthenticationClaims{
		TenantID:    tenantID,
		PartitionID: partitionID,
		AccessID:    util.IDString(),
		ContactID:   profileID,
		SessionID:   util.IDString(),
		DeviceID:    "test-device",
	}
	claims.Subject = profileID
	return claims.ClaimsToContext(ctx)
}

// SeedTenantAccess writes a tenancy_access member tuple so the profile can pass
// the TenancyAccessChecker (data access layer).
func (bs *CommerceBaseTestSuite) SeedTenantAccess(
	ctx context.Context,
	svc *frame.Service,
	tenantID, partitionID, profileID string,
) {
	auth := svc.SecurityManager().GetAuthorizer(ctx)
	tenancyPath := fmt.Sprintf("%s/%s", tenantID, partitionID)
	err := auth.WriteTuple(ctx, authz.BuildAccessTuple(tenancyPath, profileID))
	bs.Require().NoError(err, "failed to seed tenant access")
}

// SeedTenantRole writes a role tuple in the service_commerce namespace.
// Only the role tuple is needed — Keto's OPL permits resolve individual permissions.
func (bs *CommerceBaseTestSuite) SeedTenantRole(
	ctx context.Context,
	svc *frame.Service,
	tenantID, partitionID, profileID, role string,
) {
	auth := svc.SecurityManager().GetAuthorizer(ctx)
	tenancyPath := fmt.Sprintf("%s/%s", tenantID, partitionID)

	err := auth.WriteTuple(ctx, security.RelationTuple{
		Object:   security.ObjectRef{Namespace: authz.NamespaceCommerce, ID: tenancyPath},
		Relation: role,
		Subject:  security.SubjectRef{Namespace: authz.NamespaceProfile, ID: profileID},
	})
	bs.Require().NoError(err, "failed to seed tenant role")
}

// SeedShopRole writes a shop-level ReBAC tuple granting the given role to a profile.
func (bs *CommerceBaseTestSuite) SeedShopRole(ctx context.Context, svc *frame.Service, shopID, profileID, role string) {
	auth := svc.SecurityManager().GetAuthorizer(ctx)
	err := auth.WriteTuple(ctx, security.RelationTuple{
		Object:   security.ObjectRef{Namespace: authz.NamespaceShop, ID: shopID},
		Relation: role,
		Subject:  security.SubjectRef{Namespace: authz.NamespaceProfile, ID: profileID},
	})
	bs.Require().NoError(err, "failed to seed shop role")
}
