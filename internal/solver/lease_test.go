// Copyright (c) 2026 contentways
// SPDX-License-Identifier: MIT

package solver

import (
	"context"
	"errors"
	"testing"
	"time"

	coordination "k8s.io/api/coordination/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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
