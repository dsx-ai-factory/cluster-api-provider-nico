// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package controllers

import (
	"testing"

	"github.com/stretchr/testify/require"

	infrav1 "github.com/dsx-ai-factory/cluster-api-provider-nico/api/v1alpha1"
	"github.com/dsx-ai-factory/cluster-api-provider-nico/internal/nicomachine"

	nicosdk "github.com/NVIDIA/infra-controller/rest-api/sdk/standard"
)

func TestPartitionRequiresAnActiveDevice(t *testing.T) {
	ib := nicosdk.MachineCapability{Type: new("InfiniBand"), Name: new("mlx5"), InactiveDevices: []uint32{0, 1}}
	ib.SetCount(2)
	gpu := nicosdk.MachineCapability{Type: new("GPU")}
	gpu.SetCount(0)
	gpu.SetDeviceType("NVLink")
	for _, tc := range []struct {
		name               string
		capability         nicosdk.MachineCapability
		ibID, nvID, reason string
	}{
		{"all InfiniBand devices inactive", ib, "ib-partition", "", "no active InfiniBand devices"},
		{"zero NVLink devices", gpu, "", "nv-partition", "no active NVLink devices"},
		{"absent count", nicosdk.MachineCapability{Type: new("InfiniBand"), Name: new("mlx5")}, "ib-partition", "", "no active InfiniBand devices"},
		{"no partition requested", ib, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			instanceType := &nicosdk.InstanceType{MachineCapabilities: []nicosdk.MachineCapability{tc.capability}}
			machine := infrav1.NicoMachine{Spec: infrav1.NicoMachineSpec{
				AutoNetwork: true, VPCID: "vpc", InstanceTypeID: "type",
				InfinibandPartitionID: tc.ibID, NVLinkLogicalPartitionID: tc.nvID,
			}}
			instance := &nicosdk.Instance{VpcId: new("vpc"), AutoNetwork: new(true)}
			instance.SetInstanceTypeId("type")
			caps := nicomachine.ParseInstanceTypeCapabilities(instanceType)
			t.Run("create", func(t *testing.T) {
				req, err := buildInstanceCreateRequest("machine", "tenant", &machine, "cluster", "", caps, false)
				if tc.reason == "" {
					require.NoError(t, err)
					require.NotNil(t, req)
					return
				}
				require.ErrorContains(t, err, tc.reason)
				require.Nil(t, req)
			})
			t.Run("import", func(t *testing.T) {
				err := nicomachine.ValidateInstance(instance, machine, instanceType)
				if tc.reason == "" {
					require.NoError(t, err)
					return
				}
				require.ErrorContains(t, err, tc.reason)
			})
		})
	}
}

func TestPartitionExpandsAcrossRemainingActiveDevices(t *testing.T) {
	ib := nicosdk.MachineCapability{Type: new("InfiniBand"), Name: new("mlx5"), InactiveDevices: []uint32{0, 1}}
	ib.SetCount(3)
	gpu := nicosdk.MachineCapability{Type: new("GPU")}
	gpu.SetDeviceType("NVLink")
	gpu.SetCount(1)
	instanceType := &nicosdk.InstanceType{MachineCapabilities: []nicosdk.MachineCapability{ib, gpu}}
	machine := infrav1.NicoMachine{Spec: infrav1.NicoMachineSpec{
		AutoNetwork: true, VPCID: "vpc", InstanceTypeID: "type",
		InfinibandPartitionID: "ib-partition", NVLinkLogicalPartitionID: "nv-partition",
	}}
	caps := nicomachine.ParseInstanceTypeCapabilities(instanceType)
	req, err := buildInstanceCreateRequest("machine", "tenant", &machine, "cluster", "", caps, false)
	require.NoError(t, err)
	require.Len(t, req.InfinibandInterfaces, 1)
	require.Equal(t, int32(2), req.InfinibandInterfaces[0].GetDeviceInstance())
	require.Len(t, req.NvLinkInterfaces, 1)
	require.Equal(t, int32(0), req.NvLinkInterfaces[0].GetDeviceInstance())
}
