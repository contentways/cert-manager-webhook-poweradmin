// Copyright (c) 2026 contentways
// SPDX-License-Identifier: Apache-2.0

package solver

import (
	"context"
	"errors"
	"testing"
	"time"

	coordination "k8s.io/api/coordination/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestLeaseAcrossReplicas(t *testing.T) {
	a, _, _ := newTestSolver(t, "example.com")
	b := NewWithClient(a.kube, nil)
	a.leaseNamespace, a.leaseName = "test", "dns"
	b.leaseNamespace, b.leaseName = "test", "dns"
	leases := a.kube.CoordinationV1().Leases("test")
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	_, err := leases.Create(ctx, &coordination.Lease{ObjectMeta: metav1.ObjectMeta{Name: "dns"}, Spec: coordination.LeaseSpec{
		HolderIdentity: new("expired"), RenewTime: new(metav1.NewMicroTime(time.Now().Add(-time.Hour))), LeaseDurationSeconds: new(int32(60)),
	}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := a.acquireLease(ctx)
	if err != nil {
		t.Fatal(err)
	}
	short, stop := context.WithTimeout(ctx, 25*time.Millisecond)
	defer stop()
	if _, err = b.acquireLease(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected contention, got %v", err)
	}
	unlock()
	release, err := b.acquireLease(ctx)
	if err != nil {
		t.Fatal(err)
	}
	release()
}

func TestLeaseRequiredBeforeWriting(t *testing.T) {
	s, api, url := newTestSolver(t, "example.com")
	t.Setenv("LEASE_NAME", "dns")
	t.Setenv("LEASE_NAMESPACE", "")
	if err := s.Initialize(nil, nil); err == nil {
		t.Fatal("accepted incomplete lease configuration")
	}
	t.Setenv("LEASE_NAMESPACE", "test")
	if err := s.Initialize(nil, nil); err != nil {
		t.Fatal(err)
	}
	ch := challenge(t, baseConfig(url), "_acme-challenge.example.com.", "example.com.", "key")
	if err := s.Present(ch); !apierrors.IsNotFound(err) {
		t.Fatalf("missing lease: %v", err)
	}
	if err := s.CleanUp(ch); !apierrors.IsNotFound(err) {
		t.Fatalf("cleanup without lease: %v", err)
	}
	if api.puts != 0 {
		t.Fatal("wrote without lease")
	}
	leases := s.kube.CoordinationV1().Leases("test")
	l, err := leases.Create(t.Context(), &coordination.Lease{ObjectMeta: metav1.ObjectMeta{Name: "dns"}, Spec: coordination.LeaseSpec{HolderIdentity: new("unknown")}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.acquireLease(t.Context()); err == nil {
		t.Fatal("took over malformed lease")
	}
	l.Spec.HolderIdentity = nil
	if _, err = leases.Update(t.Context(), l, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	attempts := 0
	denied := errors.New("update denied")
	s.kube.(*fake.Clientset).PrependReactor("update", "leases", func(a ktesting.Action) (bool, runtime.Object, error) {
		attempts++
		switch attempts {
		case 1:
			return true, nil, denied
		case 2:
			return true, nil, apierrors.NewConflict(a.GetResource().GroupResource(), "dns", errors.New("changed"))
		default:
			return false, nil, nil
		}
	})
	if _, err = s.acquireLease(t.Context()); !errors.Is(err, denied) {
		t.Fatalf("update failure: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	release, err := s.acquireLease(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if attempts != 3 {
		t.Fatal("did not retry conflict")
	}
	if err = leases.Delete(ctx, "dns", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	release()
	if _, err = leases.Get(ctx, "dns", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("release recreated lease: %v", err)
	}
}
