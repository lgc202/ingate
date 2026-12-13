package store

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/go-cmp/cmp"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clienttesting "k8s.io/client-go/testing"

	"github.com/lgc202/ingate/internal/adminapi/errno"
	"github.com/lgc202/ingate/internal/adminapi/types"
	"github.com/lgc202/ingate/internal/pkg/projection/mysql"
	gatewayv1alpha1 "github.com/lgc202/ingate/pkg/apis/gateway/v1alpha1"
	clientfake "github.com/lgc202/ingate/pkg/generated/clientset/versioned/fake"
)

func TestGatewayCreateAndAlreadyExists(t *testing.T) {
	client := clientfake.NewSimpleClientset()
	gateways := NewGateways(client.GatewayV1alpha1(), nil)

	created, err := gateways.Create(t.Context(), "team-a", "public-gateway", gatewayv1alpha1.GatewaySpec{})
	if err != nil || created.Name != "public-gateway" {
		t.Fatalf("Create(public-gateway) = (%+v, %v), want public-gateway", created, err)
	}

	resource := gatewayv1alpha1.SchemeGroupVersion.WithResource("gateways").GroupResource()
	storageErr := apierrors.NewAlreadyExists(resource, "public-gateway")
	client.PrependReactor("create", "gateways", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, storageErr
	})

	if _, err := gateways.Create(t.Context(), "team-a", "public-gateway", gatewayv1alpha1.GatewaySpec{}); !errors.Is(err, errno.ErrAlreadyExists) {
		t.Errorf("Create(duplicate) error = %v, want errno.ErrAlreadyExists", err)
	}
}

func TestGatewayReadsQueryModelAndUpdatesAPIServer(t *testing.T) {
	ctx := context.Background()
	client := clientfake.NewSimpleClientset()
	if _, err := client.GatewayV1alpha1().Gateways("team-a").Create(ctx, &gatewayv1alpha1.Gateway{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "edge", ResourceVersion: "8"},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("seed API Server Gateway: %v", err)
	}

	client.ClearActions()
	db, query, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() error = %v, want nil", err)
	}

	t.Cleanup(func() {
		query.ExpectClose()
		if err := db.Close(); err != nil {
			t.Errorf("Close() error = %v, want nil", err)
		}

		if err := query.ExpectationsWereMet(); err != nil {
			t.Errorf("SQL expectations error = %v, want nil", err)
		}
	})

	gormDB, err := gorm.Open(gormmysql.New(gormmysql.Config{
		Conn:                      db,
		SkipInitializeWithVersion: true,
	}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("gorm.Open() error = %v, want nil", err)
	}

	gateways := NewGateways(client.GatewayV1alpha1(), mysql.New(gormDB))

	query.ExpectBegin()
	query.ExpectQuery("FROM `gateways` WHERE namespace = \\? AND name = ").WithArgs("team-a", "edge", 1).WillReturnRows(
		sqlmock.NewRows([]string{"namespace", "id", "name", "version"}).AddRow("team-a", 1, "edge", "7"),
	)
	query.ExpectQuery("FROM `gateway_listeners` WHERE gateway_id =").WillReturnRows(
		sqlmock.NewRows([]string{"id", "gateway_id", "name", "protocol", "port", "hostname"}),
	)
	query.ExpectCommit()

	got, err := gateways.Get(ctx, "team-a", "edge")
	if err != nil {
		t.Fatalf("Get Gateway from query model: %v", err)
	}

	if got.Version != "7" || len(client.Actions()) != 0 {
		t.Errorf("Get = version %q with %d API actions, want version 7 and no API actions", got.Version, len(client.Actions()))
	}

	query.ExpectBegin()
	query.ExpectQuery("SELECT count\\(\\*\\) FROM `gateways` WHERE namespace = \\?").WithArgs("team-a").WillReturnRows(
		sqlmock.NewRows([]string{"count"}).AddRow(1),
	)
	query.ExpectQuery("FROM `gateways` WHERE namespace = \\? ORDER BY name LIMIT").WithArgs("team-a", 20).WillReturnRows(
		sqlmock.NewRows([]string{"namespace", "id", "name", "version"}).AddRow("team-a", 1, "edge", "7"),
	)
	query.ExpectQuery("FROM `gateway_listeners` WHERE gateway_id IN").WillReturnRows(
		sqlmock.NewRows([]string{"id", "gateway_id", "name", "protocol", "port", "hostname"}),
	)
	query.ExpectCommit()

	page, err := gateways.List(ctx, types.ListParams{Namespace: "team-a", PageSize: 20, PageNum: 1})
	if err != nil || page.TotalCount != 1 || len(page.Items) != 1 || len(client.Actions()) != 0 {
		t.Errorf("List = %d items, total %d, err %v, API actions %d; want 1, 1, nil, 0", len(page.Items), page.TotalCount, err, len(client.Actions()))
	}

	_, err = gateways.Update(ctx, "team-a", "edge", "7", gatewayv1alpha1.GatewaySpec{})
	if !errors.Is(err, errno.ErrConflict) {
		t.Errorf("Update with stale projected version error = %v, want errno.ErrConflict", err)
	}

	if len(client.Actions()) != 1 || client.Actions()[0].GetVerb() != "get" {
		t.Errorf("Update API actions = %v, want one current-object Get", client.Actions())
	}
}

func TestHTTPRouteTranslatesAPIValidationErrorAndCopiesInput(t *testing.T) {
	client := clientfake.NewSimpleClientset()
	wantErr := apierrors.NewBadRequest("invalid route")
	client.PrependReactor("create", "httproutes", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, wantErr
	})
	_, err := NewHTTPRoutes(client.GatewayV1alpha1(), nil).Create(t.Context(), "team-a", "invalid", gatewayv1alpha1.HTTPRouteSpec{})
	if !errors.Is(err, errno.ErrInvalid) || !errors.Is(err, wantErr) {
		t.Errorf("Create() error = %v, want errno.ErrInvalid wrapping %v", err, wantErr)
	}

	input := gatewayv1alpha1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "public"},
		Spec: gatewayv1alpha1.HTTPRouteSpec{
			ParentRefs: []gatewayv1alpha1.ParentReference{
				{Name: "edge", SectionName: "http"},
				{Name: "edge", SectionName: "admin"},
			},
			Rules: []gatewayv1alpha1.HTTPRouteRule{
				{Name: "z-first", BackendRefs: []gatewayv1alpha1.BackendReference{{Name: "first"}}},
				{
					Name: "a-second",
					Matches: []gatewayv1alpha1.HTTPRouteMatch{
						{Path: &gatewayv1alpha1.PathMatch{Type: gatewayv1alpha1.PathMatchExact, Value: "/api/"}},
						{},
					},
					BackendRefs: []gatewayv1alpha1.BackendReference{{Name: "second"}},
				},
			},
		},
	}
	before := input.DeepCopy()
	want := input.DeepCopy()
	gatewayv1alpha1.SetDefaultsHTTPRoute(want)

	fresh := clientfake.NewSimpleClientset()
	fresh.PrependReactor("create", "httproutes", func(action clienttesting.Action) (bool, runtime.Object, error) {
		route := action.(clienttesting.CreateAction).GetObject().(*gatewayv1alpha1.HTTPRoute)
		if diff := cmp.Diff(before.Spec, route.Spec); diff != "" {
			t.Errorf("Create changed spec before API server defaulting (-want +got):\n%s", diff)
		}

		gatewayv1alpha1.SetDefaultsHTTPRoute(route)

		return false, nil, nil
	})

	created, err := NewHTTPRoutes(fresh.GatewayV1alpha1(), nil).Create(t.Context(), input.Namespace, input.Name, input.Spec)
	if err != nil {
		t.Fatal(err)
	}

	if len(created.Spec.Rules) != 2 || created.Spec.Rules[0].Name != "z-first" || created.Spec.Rules[1].Name != "a-second" {
		t.Fatalf("unexpected rule order: %+v", created.Spec.Rules)
	}

	if got := created.Spec.Rules[0].Matches[0].Path; got == nil || got.Type != "PathPrefix" || got.Value != "/" {
		t.Errorf("default path = %+v, want PathPrefix /", got)
	}

	stored, err := fresh.GatewayV1alpha1().HTTPRoutes("team-a").Get(t.Context(), input.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}

	if diff := cmp.Diff(want.Spec, stored.Spec); diff != "" {
		t.Errorf("saved spec (-want +got):\n%s", diff)
	}

	created.Spec.Rules[1].Matches[0].Path.Value = "/changed"
	if diff := cmp.Diff(before, &input); diff != "" {
		t.Errorf("conversion mutated caller input (-want +got):\n%s", diff)
	}
}
