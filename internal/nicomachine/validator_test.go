// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package nicomachine_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	infrav1 "github.com/dsx-ai-factory/cluster-api-provider-nico/api/v1alpha1"
	"github.com/dsx-ai-factory/cluster-api-provider-nico/internal/nicomachine"

	nicosdk "github.com/NVIDIA/infra-controller/rest-api/sdk/standard"
)

func TestValidateInstancePartitionDevices(t *testing.T) {
	ib := nicosdk.MachineCapability{Type: new("InfiniBand"), Name: new("mlx5"), InactiveDevices: []uint32{1}}
	ib.SetCount(3)
	nv := nicosdk.MachineCapability{Type: new("NVLink"), InactiveDevices: []uint32{1}}
	nv.SetCount(3)
	instanceType := &nicosdk.InstanceType{MachineCapabilities: []nicosdk.MachineCapability{ib, nv}}
	machine := infrav1.NicoMachine{Spec: infrav1.NicoMachineSpec{
		InstanceTypeID: "type-1", AutoNetwork: true, VPCID: "vpc-1",
		InfinibandPartitionID: "ib-partition", NVLinkLogicalPartitionID: "nv-partition",
	}}

	ibPort := func(index int32) nicosdk.InfiniBandInterface {
		return nicosdk.InfiniBandInterface{
			PartitionId: new("ib-partition"), Device: new("mlx5"), IsPhysical: new(true), DeviceInstance: &index,
		}
	}
	gpu := func(index int32) nicosdk.NVLinkInterface {
		return nicosdk.NVLinkInterface{NvLinkLogicalPartitionId: new("nv-partition"), DeviceInstance: &index}
	}
	for _, tc := range []struct {
		name      string
		change    func(*nicosdk.Instance)
		wantError string
	}{
		{"active devices in reverse order", func(*nicosdk.Instance) {}, ""},
		{"inactive IB port", func(i *nicosdk.Instance) { i.InfinibandInterfaces[0] = ibPort(1) }, "InfiniBand"},
		{"repeated IB port", func(i *nicosdk.Instance) { i.InfinibandInterfaces[0] = ibPort(0) }, "InfiniBand"},
		{"other IB device", func(i *nicosdk.Instance) { i.InfinibandInterfaces[0].Device = new("other") }, "InfiniBand"},
		{"nonphysical IB port", func(i *nicosdk.Instance) { i.InfinibandInterfaces[0].IsPhysical = new(false) }, "InfiniBand"},
		{"other IB partition", func(i *nicosdk.Instance) { i.InfinibandInterfaces[0].PartitionId = new("other") }, "InfiniBand"},
		{"missing IB index", func(i *nicosdk.Instance) { i.InfinibandInterfaces[1].DeviceInstance = nil }, "InfiniBand"},
		{"inactive GPU", func(i *nicosdk.Instance) { i.NvLinkInterfaces[0] = gpu(1) }, "NVLink"},
		{"repeated GPU", func(i *nicosdk.Instance) { i.NvLinkInterfaces[0] = gpu(0) }, "NVLink"},
		{"missing GPU index", func(i *nicosdk.Instance) { i.NvLinkInterfaces[1].DeviceInstance = nil }, "NVLink"},
		{"other NVLink partition", func(i *nicosdk.Instance) { i.NvLinkInterfaces[0].NvLinkLogicalPartitionId = new("other") }, "NVLink"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			instance := &nicosdk.Instance{
				VpcId:                new("vpc-1"),
				InfinibandInterfaces: []nicosdk.InfiniBandInterface{ibPort(2), ibPort(0)},
				NvLinkInterfaces:     []nicosdk.NVLinkInterface{gpu(2), gpu(0)},
			}
			instance.SetInstanceTypeId("type-1")
			tc.change(instance)
			err := nicomachine.ValidateInstance(instance, machine, instanceType)
			if tc.wantError == "" {
				assert.NoError(t, err)
			} else {
				assert.ErrorContains(t, err, tc.wantError)
			}
		})
	}
}
