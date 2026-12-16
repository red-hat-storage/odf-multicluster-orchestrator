/*
Copyright 2026 Red Hat Data Foundation.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package s3configuration

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	multiclusterv1alpha1 "github.com/red-hat-storage/odf-multicluster-orchestrator/api/v1alpha1"
	"github.com/red-hat-storage/odf-multicluster-orchestrator/pkg/utils"

	obv1alpha1 "github.com/kube-object-storage/lib-bucket-provisioner/pkg/apis/objectbucket.io/v1alpha1"
	rmn "github.com/ramendr/ramen/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	addonapiv1alpha1 "open-cluster-management.io/api/addon/v1alpha1"
	workv1 "open-cluster-management.io/api/work/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	yaml "sigs.k8s.io/yaml"
)

func TestGetOBCName(t *testing.T) {
	tests := []struct {
		name     string
		s3Config *multiclusterv1alpha1.S3Configuration
		expected string
	}{
		{
			name: "With custom OBC name",
			s3Config: &multiclusterv1alpha1.S3Configuration{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test-s3config",
				},
				Spec: multiclusterv1alpha1.S3ConfigurationSpec{
					InternalS3: &multiclusterv1alpha1.InternalS3Spec{
						OBCName: "custom-obc-name",
					},
				},
			},
			expected: "custom-obc-name",
		},
		{
			name: "Without custom OBC name",
			s3Config: &multiclusterv1alpha1.S3Configuration{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test-s3config",
				},
				Spec: multiclusterv1alpha1.S3ConfigurationSpec{
					InternalS3: &multiclusterv1alpha1.InternalS3Spec{},
				},
			},
			expected: "odrbucket-test-s3config",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := getOBCName(tt.s3Config)
			if result != tt.expected {
				t.Errorf("getOBCName() = %v, want %v", result, tt.expected)
			}
		})
	}
}

func TestReconcile_ResourceNotFound(t *testing.T) {
	r := getFakeS3ConfigurationReconciler(t)
	ctx := context.TODO()
	req := ctrl.Request{
		NamespacedName: types.NamespacedName{
			Name: "non-existent",
		},
	}

	result, err := r.Reconcile(ctx, req)
	if err != nil {
		t.Errorf("Reconcile() should not return error for not found resource. Error: %s", err)
	}
	if result.RequeueAfter != 0 {
		t.Error("Reconcile() should not requeue for not found resource")
	}
}

func TestReconcile_AddsFinalizer(t *testing.T) {
	s3Config := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-s3config",
		},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			InternalS3: &multiclusterv1alpha1.InternalS3Spec{
				ProviderCluster:  "cluster1",
				StorageClassName: "test-storage-class",
				Namespace:        "test-namespace",
			},
			ManagedClusters: []string{"cluster1", "cluster2"},
		},
	}

	r := getFakeS3ConfigurationReconciler(t, s3Config)
	ctx := context.TODO()
	req := ctrl.Request{
		NamespacedName: types.NamespacedName{
			Name: "test-s3config",
		},
	}

	_, err := r.Reconcile(ctx, req)
	if err != nil {
		t.Errorf("Reconcile() failed. Error: %s", err)
	}

	// Verify finalizer was added
	var updatedS3Config multiclusterv1alpha1.S3Configuration
	err = r.Get(ctx, req.NamespacedName, &updatedS3Config)
	if err != nil {
		t.Errorf("Failed to get S3Configuration. Error: %s", err)
	}

	if !controllerutil.ContainsFinalizer(&updatedS3Config, S3ConfigurationFinalizer) {
		t.Errorf("Finalizer was not added to S3Configuration")
	}
}

func TestReconcile_Deletion(t *testing.T) {
	now := metav1.Now()
	s3Config := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "test-s3config",
			Finalizers:        []string{S3ConfigurationFinalizer},
			DeletionTimestamp: &now,
		},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			InternalS3: &multiclusterv1alpha1.InternalS3Spec{
				ProviderCluster:  "cluster1",
				StorageClassName: "test-storage-class",
				Namespace:        "test-namespace",
			},
			ManagedClusters: []string{"cluster1", "cluster2"},
		},
	}

	r := getFakeS3ConfigurationReconciler(t, s3Config)
	ctx := context.TODO()
	req := ctrl.Request{
		NamespacedName: types.NamespacedName{
			Name: "test-s3config",
		},
	}

	// Reconcile deletion - the fake client will delete the object after finalizer removal
	// which causes status update to fail with NotFound error
	_, err := r.Reconcile(ctx, req)

	// The error is expected because after finalizer removal, the object is deleted
	// and status update fails with NotFound
	if err != nil && !errors.IsNotFound(err) {
		t.Errorf("Reconcile() failed with unexpected error. Error: %s", err)
	}
}

func TestEnsureManagedClusterAddOn(t *testing.T) {
	s3Config := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-s3config",
			UID:  "test-uid",
		},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			InternalS3: &multiclusterv1alpha1.InternalS3Spec{
				ProviderCluster:  "cluster1",
				StorageClassName: "test-storage-class",
				Namespace:        "test-namespace",
			},
			ManagedClusters: []string{"cluster1", "cluster2"},
		},
	}

	r := getFakeS3ConfigurationReconciler(t, s3Config)
	ctx := context.TODO()
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	err := r.ensureManagedClusterAddOn(ctx, logger, s3Config)
	if err != nil {
		t.Errorf("ensureManagedClusterAddOn() failed. Error: %s", err)
	}

	// Verify ClusterManagementAddOn was created
	clusterMgmtAddon := &addonapiv1alpha1.ClusterManagementAddOn{}
	err = r.Get(ctx, types.NamespacedName{Name: utils.S3ConfigAddonName}, clusterMgmtAddon)
	if err != nil {
		t.Errorf("Failed to get ClusterManagementAddOn. Error: %s", err)
	}

	if clusterMgmtAddon.Spec.AddOnMeta.DisplayName != "S3 Configuration Addon" {
		t.Errorf("ClusterManagementAddOn DisplayName incorrect. Got: %s", clusterMgmtAddon.Spec.AddOnMeta.DisplayName)
	}

	// Verify ManagedClusterAddOn was created
	managedClusterAddon := &addonapiv1alpha1.ManagedClusterAddOn{}
	err = r.Get(ctx, types.NamespacedName{
		Name:      utils.S3ConfigAddonName,
		Namespace: "cluster1",
	}, managedClusterAddon)
	if err != nil {
		t.Errorf("Failed to get ManagedClusterAddOn. Error: %s", err)
	}

	if managedClusterAddon.Spec.InstallNamespace != "test-namespace" {
		t.Errorf("ManagedClusterAddOn InstallNamespace incorrect. Got: %s", managedClusterAddon.Spec.InstallNamespace)
	}
}

func TestEnsureOBCManifestWork(t *testing.T) {
	s3Config := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-s3config",
			UID:  "test-uid",
		},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			InternalS3: &multiclusterv1alpha1.InternalS3Spec{
				ProviderCluster:  "cluster1",
				StorageClassName: "test-storage-class",
				Namespace:        "test-namespace",
				OBCName:          "custom-obc",
			},
			ManagedClusters: []string{"cluster1", "cluster2"},
		},
	}

	r := getFakeS3ConfigurationReconciler(t, s3Config)
	ctx := context.TODO()
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	created, err := r.ensureOBCManifestWork(ctx, logger, s3Config)
	if err != nil {
		t.Errorf("ensureOBCManifestWork() failed. Error: %s", err)
	}

	// Should not be created yet (no Applied condition)
	if created {
		t.Error("ensureOBCManifestWork() should return false when ManifestWork not yet Applied")
	}

	// Verify ManifestWork was created
	mw := &workv1.ManifestWork{}
	err = r.Get(ctx, types.NamespacedName{
		Name:      "s3config-test-s3config-obc",
		Namespace: "cluster1",
	}, mw)
	if err != nil {
		t.Errorf("Failed to get ManifestWork. Error: %s", err)
	}

	if len(mw.Spec.Workload.Manifests) != 1 {
		t.Errorf("ManifestWork should contain 1 manifest, got: %d", len(mw.Spec.Workload.Manifests))
	}

	// Verify the OBC is correctly configured
	if len(mw.Spec.Workload.Manifests) > 0 {
		manifest := mw.Spec.Workload.Manifests[0]
		var obc obv1alpha1.ObjectBucketClaim
		if err := json.Unmarshal(manifest.Raw, &obc); err != nil {
			t.Errorf("Failed to unmarshal OBC from manifest: %v", err)
		} else {
			if obc.Name != "custom-obc" {
				t.Errorf("OBC name incorrect. Got: %s, Want: custom-obc", obc.Name)
			}
			if obc.Namespace != "test-namespace" {
				t.Errorf("OBC namespace incorrect. Got: %s, Want: test-namespace", obc.Namespace)
			}
			if obc.Spec.StorageClassName != "test-storage-class" {
				t.Errorf("OBC StorageClassName incorrect. Got: %s, Want: test-storage-class", obc.Spec.StorageClassName)
			}
		}
	}
}

func TestEnsureWorkAgentRBAC(t *testing.T) {
	s3Config := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-s3config",
			UID:  "test-uid",
		},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			InternalS3: &multiclusterv1alpha1.InternalS3Spec{
				ProviderCluster:  "cluster1",
				StorageClassName: "test-storage-class",
				Namespace:        "test-namespace",
				OBCName:          "custom-obc",
			},
			ManagedClusters: []string{"cluster1", "cluster2"},
		},
	}

	r := getFakeS3ConfigurationReconciler(t, s3Config)
	ctx := context.TODO()
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	if err := r.ensureWorkAgentRBAC(ctx, logger, s3Config); err != nil {
		t.Errorf("ensureWorkAgentRBAC() failed. Error: %s", err)
	}

	// Verify ManifestWork was created in the provider cluster namespace
	mw := &workv1.ManifestWork{}
	err := r.Get(ctx, types.NamespacedName{
		Name:      WorkAgentRBACManifestWorkName,
		Namespace: "cluster1",
	}, mw)
	if err != nil {
		t.Errorf("Failed to get ManifestWork. Error: %s", err)
		return
	}

	if len(mw.Spec.Workload.Manifests) != 1 {
		t.Errorf("ManifestWork should contain 1 manifest, got: %d", len(mw.Spec.Workload.Manifests))
		return
	}

	// Verify the ClusterRole grants OBC access and carries the aggregate label
	var clusterRole rbacv1.ClusterRole
	if err := json.Unmarshal(mw.Spec.Workload.Manifests[0].Raw, &clusterRole); err != nil {
		t.Errorf("Failed to unmarshal ClusterRole from manifest: %v", err)
		return
	}

	if clusterRole.Name != WorkAgentOBCClusterRoleName {
		t.Errorf("ClusterRole name incorrect. Got: %s, Want: %s", clusterRole.Name, WorkAgentOBCClusterRoleName)
	}
	if clusterRole.Labels[utils.WorkAgentAggregateToLabel] != "true" {
		t.Errorf("ClusterRole missing aggregate label %s", utils.WorkAgentAggregateToLabel)
	}
	if len(clusterRole.Rules) != 1 {
		t.Fatalf("ClusterRole should have 1 rule, got: %d", len(clusterRole.Rules))
	}
	rule := clusterRole.Rules[0]
	if !slices.Contains(rule.APIGroups, "objectbucket.io") || !slices.Contains(rule.Resources, "objectbucketclaims") {
		t.Errorf("ClusterRole rule does not grant objectbucketclaims access: %+v", rule)
	}

	// Ensure it is idempotent
	if err := r.ensureWorkAgentRBAC(ctx, logger, s3Config); err != nil {
		t.Errorf("ensureWorkAgentRBAC() not idempotent. Error: %s", err)
	}
}

func TestEnsureOBCManifestWork_Applied(t *testing.T) {
	s3Config := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-s3config",
			UID:  "test-uid",
		},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			InternalS3: &multiclusterv1alpha1.InternalS3Spec{
				ProviderCluster:  "cluster1",
				StorageClassName: "test-storage-class",
				Namespace:        "test-namespace",
			},
			ManagedClusters: []string{"cluster1", "cluster2"},
		},
	}

	// Create ManifestWork with Applied condition
	mw := &workv1.ManifestWork{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "s3config-test-s3config-obc",
			Namespace: "cluster1",
		},
		Status: workv1.ManifestWorkStatus{
			Conditions: []metav1.Condition{
				{
					Type:   "Applied",
					Status: metav1.ConditionTrue,
				},
			},
		},
	}

	r := getFakeS3ConfigurationReconciler(t, s3Config, mw)
	ctx := context.TODO()
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	created, err := r.ensureOBCManifestWork(ctx, logger, s3Config)
	if err != nil {
		t.Errorf("ensureOBCManifestWork() failed. Error: %s", err)
	}

	if !created {
		t.Error("ensureOBCManifestWork() should return true when ManifestWork is Applied")
	}
}

func TestValidateSecret(t *testing.T) {
	tests := []struct {
		name      string
		secret    *corev1.Secret
		expectErr bool
	}{
		{
			name: "Valid secret with all required keys",
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-secret",
					Namespace: "test-namespace",
				},
				Data: map[string][]byte{
					utils.AwsAccessKeyId:     []byte("access-key"),
					utils.AwsSecretAccessKey: []byte("secret-key"),
					utils.S3BucketName:       []byte("test-bucket"),
					utils.S3Endpoint:         []byte("http://test-endpoint"),
					utils.S3Region:           []byte("us-east-1"),
				},
			},
			expectErr: false,
		},
		{
			name: "Missing AWS_ACCESS_KEY_ID",
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-secret",
					Namespace: "test-namespace",
				},
				Data: map[string][]byte{
					utils.AwsSecretAccessKey: []byte("secret-key"),
					utils.S3BucketName:       []byte("test-bucket"),
					utils.S3Endpoint:         []byte("http://test-endpoint"),
					utils.S3Region:           []byte("us-east-1"),
				},
			},
			expectErr: true,
		},
		{
			name: "Missing S3_BUCKET",
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-secret",
					Namespace: "test-namespace",
				},
				Data: map[string][]byte{
					utils.AwsAccessKeyId:     []byte("access-key"),
					utils.AwsSecretAccessKey: []byte("secret-key"),
					utils.S3Endpoint:         []byte("http://test-endpoint"),
					utils.S3Region:           []byte("us-east-1"),
				},
			},
			expectErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := getFakeS3ConfigurationReconciler(t, tt.secret)
			ctx := context.TODO()
			logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

			err := r.validateSecret(ctx, logger, tt.secret)
			if (err != nil) != tt.expectErr {
				t.Errorf("validateSecret() error = %v, expectErr %v", err, tt.expectErr)
			}
		})
	}
}

func TestEnsureRamenSecret(t *testing.T) {
	s3Config := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-s3config",
			UID:  "test-uid",
		},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			InternalS3: &multiclusterv1alpha1.InternalS3Spec{
				ProviderCluster:  "cluster1",
				StorageClassName: "test-storage-class",
				Namespace:        "test-namespace",
			},
			ManagedClusters: []string{"cluster1", "cluster2"},
		},
	}

	sourceSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "source-secret",
			Namespace: "cluster1",
		},
		Data: map[string][]byte{
			utils.AwsAccessKeyId:     []byte("access-key"),
			utils.AwsSecretAccessKey: []byte("secret-key"),
			utils.S3BucketName:       []byte("test-bucket"),
			utils.S3Endpoint:         []byte("http://test-endpoint"),
			utils.S3Region:           []byte("us-east-1"),
		},
	}

	r := getFakeS3ConfigurationReconciler(t, s3Config, sourceSecret)
	ctx := context.TODO()
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	secretName := fmt.Sprintf("s3config-%v", utils.FnvHash("test-s3config"))

	err := r.ensureRamenSecret(ctx, logger, s3Config, sourceSecret, secretName)
	if err != nil {
		t.Errorf("ensureRamenSecret() failed. Error: %s", err)
	}

	// Verify Ramen secret was created
	ramenSecret := &corev1.Secret{}
	err = r.Get(ctx, types.NamespacedName{
		Name:      secretName,
		Namespace: r.CurrentNamespace,
	}, ramenSecret)
	if err != nil {
		t.Errorf("Failed to get Ramen secret. Error: %s", err)
	}

	// Verify secret data
	if string(ramenSecret.Data[utils.AwsAccessKeyId]) != "access-key" {
		t.Errorf("Ramen secret AWS_ACCESS_KEY_ID incorrect. Got: %s", string(ramenSecret.Data[utils.AwsAccessKeyId]))
	}
	if string(ramenSecret.Data[utils.AwsSecretAccessKey]) != "secret-key" {
		t.Errorf("Ramen secret AWS_SECRET_ACCESS_KEY incorrect. Got: %s", string(ramenSecret.Data[utils.AwsSecretAccessKey]))
	}

	// Verify labels and annotations
	if ramenSecret.Labels[utils.CreatedByLabelKey] != utils.S3ConfigAddonName {
		t.Errorf("Ramen secret label incorrect. Got: %s", ramenSecret.Labels[utils.CreatedByLabelKey])
	}
}

func TestEnsureDRClusters(t *testing.T) {
	s3Config := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-s3config",
			UID:  "test-uid",
		},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			InternalS3: &multiclusterv1alpha1.InternalS3Spec{
				ProviderCluster:  "cluster1",
				StorageClassName: "test-storage-class",
				Namespace:        "test-namespace",
			},
			ManagedClusters: []string{"cluster1", "cluster2"},
		},
	}

	r := getFakeS3ConfigurationReconciler(t, s3Config)
	ctx := context.TODO()
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	err := r.ensureDrClusters(ctx, logger, s3Config)
	if err != nil {
		t.Errorf("ensureDrClusters() failed. Error: %s", err)
	}

	// Verify DRClusters were created for both clusters
	for _, clusterName := range s3Config.Spec.ManagedClusters {
		drCluster := &rmn.DRCluster{}
		err = r.Get(ctx, types.NamespacedName{Name: clusterName}, drCluster)
		if err != nil {
			t.Errorf("Failed to get DRCluster for cluster %s. Error: %s", clusterName, err)
		}

		if drCluster.Spec.S3ProfileName != s3Config.Name {
			t.Errorf("DRCluster S3ProfileName incorrect. Got: %s, Want: %s", drCluster.Spec.S3ProfileName, s3Config.Name)
		}
	}
}

func TestReconcilePhases_StatusProgression(t *testing.T) {
	s3Config := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-s3config",
			UID:  "test-uid",
		},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			InternalS3: &multiclusterv1alpha1.InternalS3Spec{
				ProviderCluster:  "cluster1",
				StorageClassName: "test-storage-class",
				Namespace:        "test-namespace",
			},
			ManagedClusters: []string{"cluster1", "cluster2"},
		},
	}

	r := getFakeS3ConfigurationReconciler(t, s3Config)
	ctx := context.TODO()
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	// First reconcile should set status to Pending and add finalizer
	result, err := r.reconcilePhases(ctx, logger, s3Config)
	// This will error because we don't have all required resources, but that's expected
	if err == nil {
		t.Log("Expected error due to missing resources, but continuing test")
	}

	// Should requeue after adding finalizer
	if result.RequeueAfter == 0 {
		t.Error("Expected RequeueAfter to be set after adding finalizer")
	}

	// Verify finalizer was added
	if !controllerutil.ContainsFinalizer(s3Config, S3ConfigurationFinalizer) {
		t.Error("Finalizer should be added during first reconcile")
	}
}

func TestValidateManagedClustersUniqueness_NoDuplicates(t *testing.T) {
	s3Config := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-s3config",
		},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			InternalS3: &multiclusterv1alpha1.InternalS3Spec{
				ProviderCluster:  "cluster1",
				StorageClassName: "test-storage-class",
				Namespace:        "test-namespace",
			},
			ManagedClusters: []string{"cluster1", "cluster2"},
		},
	}

	r := getFakeS3ConfigurationReconciler(t, s3Config)
	ctx := context.TODO()
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	err := r.validateManagedClustersUniqueness(ctx, logger, s3Config)
	if err != nil {
		t.Errorf("validateManagedClustersUniqueness() should not return error when no conflicts. Error: %s", err)
	}
}

func TestValidateManagedClustersUniqueness_DuplicateWithinSameConfig(t *testing.T) {
	s3Config := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-s3config",
		},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			InternalS3: &multiclusterv1alpha1.InternalS3Spec{
				ProviderCluster:  "cluster1",
				StorageClassName: "test-storage-class",
				Namespace:        "test-namespace",
			},
			ManagedClusters: []string{"cluster1", "cluster2", "cluster1"}, // duplicate cluster1
		},
	}

	r := getFakeS3ConfigurationReconciler(t)
	ctx := context.TODO()
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	err := r.validateManagedClustersUniqueness(ctx, logger, s3Config)
	if err == nil {
		t.Error("validateManagedClustersUniqueness() should return error for duplicate clusters within same config")
	}
}

func TestValidateManagedClustersUniqueness_ConflictWithOtherS3Config(t *testing.T) {
	// Existing S3Configuration
	existingS3Config := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "existing-s3config",
		},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			InternalS3: &multiclusterv1alpha1.InternalS3Spec{
				ProviderCluster:  "cluster1",
				StorageClassName: "test-storage-class",
				Namespace:        "test-namespace",
			},
			ManagedClusters: []string{"cluster1", "cluster2"},
		},
	}

	// New S3Configuration trying to use cluster2 (already used by existingS3Config)
	newS3Config := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "new-s3config",
		},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			InternalS3: &multiclusterv1alpha1.InternalS3Spec{
				ProviderCluster:  "cluster2",
				StorageClassName: "test-storage-class",
				Namespace:        "test-namespace",
			},
			ManagedClusters: []string{"cluster2", "cluster3"},
		},
	}

	r := getFakeS3ConfigurationReconciler(t, existingS3Config)
	ctx := context.TODO()
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	err := r.validateManagedClustersUniqueness(ctx, logger, newS3Config)
	if err == nil {
		t.Error("validateManagedClustersUniqueness() should return error when cluster is used by another S3Configuration")
	}
	if err != nil && !strings.Contains(err.Error(), "cluster2") {
		t.Errorf("Error message should mention conflicting cluster. Got: %s", err.Error())
	}
}

func TestValidateManagedClustersUniqueness_NoConflictWithSelf(t *testing.T) {
	// Existing S3Configuration
	s3Config := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-s3config",
		},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			InternalS3: &multiclusterv1alpha1.InternalS3Spec{
				ProviderCluster:  "cluster1",
				StorageClassName: "test-storage-class",
				Namespace:        "test-namespace",
			},
			ManagedClusters: []string{"cluster1", "cluster2"},
		},
	}

	r := getFakeS3ConfigurationReconciler(t, s3Config)
	ctx := context.TODO()
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	// Validating the same S3Config should not report conflict with itself
	err := r.validateManagedClustersUniqueness(ctx, logger, s3Config)
	if err != nil {
		t.Errorf("validateManagedClustersUniqueness() should not report conflict with itself. Error: %s", err)
	}
}

func TestValidateNoDRPolicyUsesClusters_NoPolicies(t *testing.T) {
	s3Config := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-s3config",
		},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			ManagedClusters: []string{"cluster1", "cluster2"},
		},
	}

	r := getFakeS3ConfigurationReconciler(t, s3Config)
	ctx := context.TODO()
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	err := r.validateNoDRPolicyUsesClusters(ctx, logger, s3Config)
	if err != nil {
		t.Errorf("validateNoDRPolicyUsesClusters() should not error when no DRPolicies exist. Error: %s", err)
	}
}

func TestValidateNoDRPolicyUsesClusters_PolicyUsesCluster(t *testing.T) {
	s3Config := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-s3config",
		},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			ManagedClusters: []string{"cluster1", "cluster2"},
		},
	}

	drPolicy := &rmn.DRPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-drpolicy",
		},
		Spec: rmn.DRPolicySpec{
			DRClusters: []string{"cluster1", "cluster3"},
		},
	}

	r := getFakeS3ConfigurationReconciler(t, s3Config, drPolicy)
	ctx := context.TODO()
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	err := r.validateNoDRPolicyUsesClusters(ctx, logger, s3Config)
	if err == nil {
		t.Error("validateNoDRPolicyUsesClusters() should return error when DRPolicy uses cluster")
	}
	if err != nil && !strings.Contains(err.Error(), "cluster1") {
		t.Errorf("Error should mention the conflicting cluster. Got: %s", err.Error())
	}
}

func TestValidateNoDRPolicyUsesClusters_PolicyUsesNoOverlappingClusters(t *testing.T) {
	s3Config := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-s3config",
		},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			ManagedClusters: []string{"cluster1", "cluster2"},
		},
	}

	drPolicy := &rmn.DRPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-drpolicy",
		},
		Spec: rmn.DRPolicySpec{
			DRClusters: []string{"cluster3", "cluster4"},
		},
	}

	r := getFakeS3ConfigurationReconciler(t, s3Config, drPolicy)
	ctx := context.TODO()
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	err := r.validateNoDRPolicyUsesClusters(ctx, logger, s3Config)
	if err != nil {
		t.Errorf("validateNoDRPolicyUsesClusters() should not error when DRPolicy uses different clusters. Error: %s", err)
	}
}

func TestFindS3ConfigsForDRPolicy(t *testing.T) {
	s3Config1 := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "s3config1",
		},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			ManagedClusters: []string{"cluster1", "cluster2"},
		},
	}

	s3Config2 := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{
			Name: "s3config2",
		},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			ManagedClusters: []string{"cluster3", "cluster4"},
		},
	}

	drPolicy := &rmn.DRPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-drpolicy",
		},
		Spec: rmn.DRPolicySpec{
			DRClusters: []string{"cluster1", "cluster3"},
		},
	}

	r := getFakeS3ConfigurationReconciler(t, s3Config1, s3Config2, drPolicy)
	ctx := context.TODO()

	requests := r.findS3ConfigsForDRPolicy(ctx, drPolicy)

	// Should return both s3config1 and s3config2 since they both have overlapping clusters
	if len(requests) != 2 {
		t.Errorf("Expected 2 reconcile requests, got %d", len(requests))
	}
}

func TestFindS3ConfigForSecret(t *testing.T) {
	externalCfg := func(name, secretNS, secretName string) *multiclusterv1alpha1.S3Configuration {
		return &multiclusterv1alpha1.S3Configuration{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec: multiclusterv1alpha1.S3ConfigurationSpec{
				ExternalS3: &multiclusterv1alpha1.ExternalS3Spec{
					SecretRef: multiclusterv1alpha1.SecretReference{Name: secretName, Namespace: secretNS},
				},
				ManagedClusters: []string{name + "-cluster"},
			},
		}
	}
	internalCfg := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{Name: "internal"},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			InternalS3: &multiclusterv1alpha1.InternalS3Spec{
				ProviderCluster:  "cluster1",
				StorageClassName: "sc",
				Namespace:        "openshift-storage",
			},
			ManagedClusters: []string{"cluster1", "cluster2"},
		},
	}

	r := getFakeS3ConfigurationReconciler(t,
		internalCfg,
		externalCfg("ext-match", "openshift-dr-system", "ext-creds"),
		externalCfg("ext-other-name", "openshift-dr-system", "other-creds"),
		externalCfg("ext-other-ns", "other-ns", "ext-creds"),
	)

	secret := func(ns, name string) *corev1.Secret {
		return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: ns,
			Labels:    map[string]string{utils.CreatedByLabelKey: utils.S3ConfigAddonName},
		}}
	}

	tests := []struct {
		name   string
		secret *corev1.Secret
		want   []string
	}{
		{
			name:   "addon-synced secret in provider cluster namespace enqueues the internal config",
			secret: secret("cluster1", "odrbucket-internal"),
			want:   []string{"internal"},
		},
		{
			name:   "referenced external secret enqueues only its S3Configuration",
			secret: secret("openshift-dr-system", "ext-creds"),
			want:   []string{"ext-match"},
		},
		{
			name:   "unreferenced secret enqueues nothing",
			secret: secret("openshift-dr-system", "unrelated"),
			want:   nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, req := range r.findS3ConfigForSecret(context.TODO(), tt.secret) {
				got = append(got, req.Name)
			}
			assert.ElementsMatch(t, tt.want, got)
		})
	}
}

// Helper function to create a fake reconciler with optional initial objects
func getFakeS3ConfigurationReconciler(t *testing.T, initObjs ...runtime.Object) S3ConfigurationReconciler {
	scheme := runtime.NewScheme()
	err := multiclusterv1alpha1.AddToScheme(scheme)
	assert.NoError(t, err)
	err = corev1.AddToScheme(scheme)
	assert.NoError(t, err)
	err = addonapiv1alpha1.AddToScheme(scheme)
	assert.NoError(t, err)
	err = workv1.AddToScheme(scheme)
	assert.NoError(t, err)
	err = rmn.AddToScheme(scheme)
	assert.NoError(t, err)
	err = obv1alpha1.AddToScheme(scheme)
	assert.NoError(t, err)

	client := fake.NewClientBuilder().
		WithScheme(scheme).
		WithRuntimeObjects(initObjs...).
		WithStatusSubresource(&multiclusterv1alpha1.S3Configuration{}).
		Build()

	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	return S3ConfigurationReconciler{
		Client:           client,
		Scheme:           scheme,
		Logger:           logger,
		CurrentNamespace: "openshift-operators",
	}
}

func TestReconcile_ExternalS3(t *testing.T) {
	ctx := context.TODO()
	const currentNamespace = "openshift-operators"

	s3Config := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{Name: "ext-s3"},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			ExternalS3: &multiclusterv1alpha1.ExternalS3Spec{
				SecretRef: multiclusterv1alpha1.SecretReference{
					Name:      "ext-s3-creds",
					Namespace: currentNamespace,
				},
			},
			ManagedClusters: []string{"cluster1", "cluster2"},
		},
	}

	// User-provided source secret. It must carry the created-by label, because the
	// manager only caches Secrets with that label.
	sourceSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "ext-s3-creds",
			Namespace: currentNamespace,
			Labels:    map[string]string{utils.CreatedByLabelKey: utils.S3ConfigAddonName},
		},
		Data: map[string][]byte{
			utils.AwsAccessKeyId:     []byte("access-key"),
			utils.AwsSecretAccessKey: []byte("secret-key"),
			utils.S3BucketName:       []byte("ext-bucket"),
			utils.S3Endpoint:         []byte("https://s3.example.com"),
			utils.S3Region:           []byte("us-east-1"),
		},
	}

	// Ramen hub operator config must exist for the profile update to succeed.
	emptyConfig, err := yaml.Marshal(rmn.RamenConfig{})
	assert.NoError(t, err)
	ramenCM := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: utils.RamenHubOperatorConfigName, Namespace: currentNamespace},
		Data:       map[string]string{"ramen_manager_config.yaml": string(emptyConfig)},
	}

	r := getFakeS3ConfigurationReconciler(t, s3Config, sourceSecret, ramenCM)
	req := ctrl.Request{NamespacedName: types.NamespacedName{Name: "ext-s3"}}

	// First reconcile adds the finalizer and requeues; second does the work.
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatalf("Reconcile() (finalizer pass) failed: %s", err)
	}
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatalf("Reconcile() (configure pass) failed: %s", err)
	}

	// Ramen secret copied into the operator namespace, named after the CR.
	ramenSecret := &corev1.Secret{}
	secretName := fmt.Sprintf("s3config-%v", utils.FnvHash("ext-s3"))
	if err := r.Get(ctx, types.NamespacedName{Name: secretName, Namespace: currentNamespace}, ramenSecret); err != nil {
		t.Fatalf("expected Ramen secret to be created: %s", err)
	}
	if string(ramenSecret.Data[utils.AwsAccessKeyId]) != "access-key" {
		t.Errorf("Ramen secret AWS_ACCESS_KEY_ID = %q, want access-key", ramenSecret.Data[utils.AwsAccessKeyId])
	}

	// Ramen configmap gained the S3 profile named after the CR.
	cm := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Name: utils.RamenHubOperatorConfigName, Namespace: currentNamespace}, cm); err != nil {
		t.Fatalf("failed to get ramen configmap: %s", err)
	}
	if !strings.Contains(cm.Data["ramen_manager_config.yaml"], "ext-s3") {
		t.Errorf("expected s3 profile 'ext-s3' in ramen config, got: %s", cm.Data["ramen_manager_config.yaml"])
	}

	// One DRCluster per managed cluster, referencing the CR's profile.
	for _, name := range []string{"cluster1", "cluster2"} {
		drc := &rmn.DRCluster{}
		if err := r.Get(ctx, types.NamespacedName{Name: name}, drc); err != nil {
			t.Errorf("expected DRCluster %q to be created: %s", name, err)
			continue
		}
		if drc.Spec.S3ProfileName != "ext-s3" {
			t.Errorf("DRCluster %q s3ProfileName = %q, want ext-s3", name, drc.Spec.S3ProfileName)
		}
	}

	// Status reflects success.
	updated := &multiclusterv1alpha1.S3Configuration{}
	if err := r.Get(ctx, types.NamespacedName{Name: "ext-s3"}, updated); err != nil {
		t.Fatalf("failed to get s3config: %s", err)
	}
	if updated.Status.Phase != multiclusterv1alpha1.S3ConfigurationPhaseReady {
		t.Errorf("Status.Phase = %q, want Ready", updated.Status.Phase)
	}
	if len(updated.Status.ConfiguredClusters) != 2 {
		t.Errorf("Status.ConfiguredClusters = %v, want 2 clusters", updated.Status.ConfiguredClusters)
	}
	if updated.Status.Type != multiclusterv1alpha1.S3TypeExternal {
		t.Errorf("Status.Type = %q, want %q", updated.Status.Type, multiclusterv1alpha1.S3TypeExternal)
	}
}

func TestReconcilePhases_ExternalS3SecretOutsideOperatorNamespace(t *testing.T) {
	// Pre-set the finalizer and hub-recovery label so reconcilePhases reaches the
	// ExternalS3 secret validation on this call.
	s3Config := &multiclusterv1alpha1.S3Configuration{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "ext-s3",
			Finalizers: []string{S3ConfigurationFinalizer},
			Labels:     map[string]string{utils.HubRecoveryLabel: ""},
		},
		Spec: multiclusterv1alpha1.S3ConfigurationSpec{
			ExternalS3: &multiclusterv1alpha1.ExternalS3Spec{
				SecretRef: multiclusterv1alpha1.SecretReference{
					Name:      "ext-s3-creds",
					Namespace: "dr-system",
				},
			},
			ManagedClusters: []string{"cluster1", "cluster2"},
		},
	}
	sourceSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "ext-s3-creds",
			Namespace: "dr-system",
			Labels:    map[string]string{utils.CreatedByLabelKey: utils.S3ConfigAddonName},
		},
	}

	r := getFakeS3ConfigurationReconciler(t, s3Config, sourceSecret)
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

	_, err := r.reconcilePhases(context.TODO(), logger, s3Config)
	assert.EqualError(t, err, "expected the external secret to be in openshift-operators, found in dr-system")

	// Nothing should be propagated to Ramen for a rejected secret.
	ramenSecret := &corev1.Secret{}
	secretName := fmt.Sprintf("s3Config-%v", utils.FnvHash("ext-s3"))
	err = r.Get(context.TODO(), types.NamespacedName{Name: secretName, Namespace: r.CurrentNamespace}, ramenSecret)
	assert.True(t, errors.IsNotFound(err), "expected no Ramen secret, got err=%v", err)
}

func TestReconcilePhases_SetsStatusType(t *testing.T) {
	tests := []struct {
		name     string
		spec     multiclusterv1alpha1.S3ConfigurationSpec
		wantType multiclusterv1alpha1.S3Type
	}{
		{
			name: "InternalS3",
			spec: multiclusterv1alpha1.S3ConfigurationSpec{
				InternalS3: &multiclusterv1alpha1.InternalS3Spec{
					ProviderCluster:  "cluster1",
					StorageClassName: "test-storage-class",
					Namespace:        "test-namespace",
				},
				ManagedClusters: []string{"cluster1"},
			},
			wantType: multiclusterv1alpha1.S3TypeInternal,
		},
		{
			name: "ExternalS3",
			spec: multiclusterv1alpha1.S3ConfigurationSpec{
				ExternalS3: &multiclusterv1alpha1.ExternalS3Spec{
					SecretRef: multiclusterv1alpha1.SecretReference{
						Name:      "ext-s3-creds",
						Namespace: "openshift-operators",
					},
				},
				ManagedClusters: []string{"cluster1"},
			},
			wantType: multiclusterv1alpha1.S3TypeExternal,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Pre-set the finalizer and hub-recovery label so reconcilePhases moves
			// past the first (finalizer-adding) pass and reaches the status.Type
			// assignment on this same call, regardless of how the rest of the
			// reconcile (missing secrets, addons, etc.) turns out.
			s3Config := &multiclusterv1alpha1.S3Configuration{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "test-s3config",
					Finalizers: []string{S3ConfigurationFinalizer},
					Labels:     map[string]string{utils.HubRecoveryLabel: ""},
				},
				Spec: tt.spec,
			}

			r := getFakeS3ConfigurationReconciler(t, s3Config)
			ctx := context.TODO()
			logger := slog.New(slog.NewTextHandler(os.Stdout, nil))

			// Downstream steps (secret lookup, addon deployment, etc.) are expected
			// to fail or requeue in this minimal fixture; only status.Type matters here.
			if _, err := r.reconcilePhases(ctx, logger, s3Config); err != nil {
				t.Logf("reconcilePhases returned expected error from incomplete fixture: %s", err)
			}

			if s3Config.Status.Type != tt.wantType {
				t.Errorf("Status.Type = %q, want %q", s3Config.Status.Type, tt.wantType)
			}
		})
	}
}
