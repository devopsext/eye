package forest

import (
	"bufio"
	"cmp"
	"encoding/gob"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/devopsext/eye/common"
	sreCommon "github.com/devopsext/sre/common"
	"github.com/devopsext/utils"
	"github.com/e-XpertSolutions/go-iforest/v2/iforest"
)

type ApplicationCasePattern struct {
	inRequests   common.CaseLevel
	inThroughput common.CaseLevel
	inLatency    common.CaseLevel
	inErrors     common.CaseLevel

	outRequests   common.CaseLevel
	outThroughput common.CaseLevel
	outLatency    common.CaseLevel
	outErrors     common.CaseLevel

	appCPU common.CaseLevel
	appMem common.CaseLevel
}

type ApplicationCase struct {
	name        string
	description string
	impact      common.CaseImpact
	category    common.CaseCategory
	pattern     ApplicationCasePattern
}

type ApplicationCaseVerdict struct {
	acase *ApplicationCase
	score int
}

type ApplicationCases struct {
	list []*ApplicationCase
}

type ApplicationTrafficValues map[common.TrafficKind]*common.Traffic
type ApplicationLatencyValue *common.Latency
type ApplicationErrorsValue *common.Errors
type ApplicationSaturationValue *common.Saturation

type ApplicationFramePoint struct {
	timestamp time.Time
	value     float64
	max       float64
	min       float64
	med       float64
}

type ApplicationFramePoints struct {
	inRequests    *ApplicationFramePoint
	inThroughput  *ApplicationFramePoint
	inLatency     *ApplicationFramePoint
	inErrors      *ApplicationFramePoint
	outRequests   *ApplicationFramePoint
	outThroughput *ApplicationFramePoint
	outLatency    *ApplicationFramePoint
	outErrors     *ApplicationFramePoint
	appCPU        *ApplicationFramePoint
	appMem        *ApplicationFramePoint
}

type ApplicationFrame struct {
	//
	name string
	hash common.Hash
	//
	kind      string
	dimension string
	hosts     []common.Hash
	outgoings []common.Hash
	//
	stamp common.Stamp
	begin common.Stamp
	end   common.Stamp
	//
	inRequests   ApplicationTrafficValues
	inThroughput ApplicationTrafficValues
	inLatency    ApplicationLatencyValue
	inErrors     ApplicationErrorsValue
	//
	appCPU ApplicationSaturationValue
	appMem ApplicationSaturationValue
	//
	outRequests   ApplicationTrafficValues
	outThroughput ApplicationTrafficValues
	outLatency    ApplicationLatencyValue
	outErrors     ApplicationErrorsValue
}

type ApplicationTrafficSlots struct {
	MaxSlots  int
	KeyToSlot map[common.TrafficKind]int
	SlotToKey []common.TrafficKind
	IsFitted  bool
}

type ApplicationFeatureStats struct {
	Median float64
	Q1     float64
	Q3     float64
	IQR    float64
}

// K = 1.5 (Default / Standard Outlier Threshold)
// Corresponds to standard statistical "mild outliers" (roughly equivalent to 2.7sigma on a normal distribution).
// Anything exceeding $Q3 + 1.5 * IQR is immediately labeled High without needing the Isolation Forest's confirmation.

// K = 3.0 ("Extreme" Outlier Threshold)
// Expands the normal band significantly (roughly 4.7 sigma). Only massive spikes trigger direct High
// leaving subtle or multi-metric correlations to be decided by the Isolation Forest

// Lowering K (e.g., 1.0): Tightens the envelope, making the engine more sensitive to smaller deviations.
// Raising K (e.g., 2.0 - 3.0): Broadens the envelope, reducing alert noise for services with naturally spiky or high-variance diurnal traffic patterns.

type ApplicationProfiler struct {
	Buckets [][]*ApplicationFeatureStats
	K       float64
	Kind    common.ForestProfilerKind
}

type ApplicationEngineOptions struct {
	Path                  string
	TreesNumber           int
	SubsampleSize         int
	OutlierRatio          float64
	InRequestsMaxSlots    int
	InThroughputMaxSlots  int
	OutRequestsMaxSlots   int
	OutThroughputMaxSlots int
	RangeMultiplier       float64
	ProfileKind           string
	ShiftWeights          string
}

type ApplicationEngineFileIncoming struct {
	ReqSlots  *ApplicationTrafficSlots
	ThruSlots *ApplicationTrafficSlots
	Forest    *iforest.Forest
	Profile   *ApplicationProfiler
	Data      [][]float64
}

type ApplicationEngineFileOutgoing = ApplicationEngineFileIncoming

type ApplicationEngineFileSaturation struct {
	Forest  *iforest.Forest
	Profile *ApplicationProfiler
	Data    [][]float64
}

type ApplicationEngineFileV001 struct {
	Ident      string
	Stamps     []common.Stamp
	Hosts      []string
	Minutes    []int
	Incoming   ApplicationEngineFileIncoming
	Saturation ApplicationEngineFileSaturation
	Outgoing   ApplicationEngineFileOutgoing
}

type ApplicationEngine struct {
	ident   string
	hash    common.Hash
	hosts   []common.Hash
	options *ApplicationEngineOptions

	inReqSlots  *ApplicationTrafficSlots
	inThruSlots *ApplicationTrafficSlots

	outReqSlots  *ApplicationTrafficSlots
	outThruSlots *ApplicationTrafficSlots

	stamps  []common.Stamp
	minutes []int
	inData  [][]float64
	satData [][]float64
	outData [][]float64

	inForest  *iforest.Forest
	satForest *iforest.Forest
	outForest *iforest.Forest

	inProfiler  *ApplicationProfiler
	satProfiler *ApplicationProfiler
	outProfiler *ApplicationProfiler

	shiftWeights []common.ForestShiftWeight
	logger       sreCommon.Logger
}

const (
	ApplicationEngineV001 = "0.0.1"
)

// ApplicationCase

func (c *ApplicationCase) SamePattern(pattern ApplicationCasePattern) bool {

	return c.pattern.inRequests == pattern.inRequests &&
		c.pattern.inThroughput == pattern.inThroughput &&
		c.pattern.inLatency == pattern.inLatency &&
		c.pattern.inErrors == pattern.inErrors &&
		c.pattern.outRequests == pattern.outRequests &&
		c.pattern.outThroughput == pattern.outThroughput &&
		c.pattern.outLatency == pattern.outLatency &&
		c.pattern.outErrors == pattern.outErrors &&
		c.pattern.appCPU == pattern.appCPU &&
		c.pattern.appMem == pattern.appMem
}

func NewApplicationCase(impact common.CaseImpact, category common.CaseCategory, name, description string, pattern ApplicationCasePattern) *ApplicationCase {

	return &ApplicationCase{
		name:        name,
		description: description,
		impact:      impact,
		category:    category,
		pattern:     pattern,
	}
}

// ApplicationCases

func (ac *ApplicationCases) Items() []*ApplicationCase {
	return ac.list
}

func (ac *ApplicationCases) FindBypattern(pattern ApplicationCasePattern) *ApplicationCase {

	var r *ApplicationCase
	for _, c := range ac.list {

		if c.SamePattern(pattern) {
			return c
		}
	}
	return r
}

func (ac *ApplicationCases) Add(impact common.CaseImpact, category common.CaseCategory, name, description string, pattern ApplicationCasePattern) *ApplicationCase {

	c := ac.FindBypattern(pattern)
	if !utils.IsEmpty(c) {
		return c
	}
	c = NewApplicationCase(impact, category, name, description, pattern)
	ac.list = append(ac.list, c)
	return c
}

func (ac *ApplicationCases) getScore(observed, expected *ApplicationCasePattern) int {

	score := 0
	check := func(obs, exp common.CaseLevel) {
		if obs == exp {
			score++
		}
	}

	check(observed.inRequests, expected.inRequests)
	check(observed.inThroughput, expected.inThroughput)
	check(observed.inLatency, expected.inLatency)
	check(observed.inErrors, expected.inErrors)
	check(observed.appCPU, expected.appCPU)
	check(observed.appMem, expected.appMem)
	check(observed.outRequests, expected.outRequests)
	check(observed.outThroughput, expected.outThroughput)
	check(observed.outLatency, expected.outLatency)
	check(observed.outErrors, expected.outErrors)

	return score
}

func (ac *ApplicationCases) Match(pattern *ApplicationCasePattern) (*ApplicationCase, int) {

	bestScore := -1
	var bestCase *ApplicationCase

	if pattern == nil {
		return bestCase, bestScore
	}

	for _, c := range ac.list {
		score := ac.getScore(pattern, &c.pattern)
		if score > bestScore {
			bestScore = score
			bestCase = c
		}
	}

	return bestCase, bestScore
}

func NewApplicationCases() *ApplicationCases {

	cases := &ApplicationCases{}

	cases.Add(common.CaseImpactZero, common.CaseCategoryHealthy,
		"Healthy Steady State",
		"All metrics inside baseline quantiles",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelNormal,
			inThroughput:  common.CaseLevelNormal,
			inLatency:     common.CaseLevelNormal,
			inErrors:      common.CaseLevelNormal,
			appCPU:        common.CaseLevelNormal,
			appMem:        common.CaseLevelNormal,
			outRequests:   common.CaseLevelNormal,
			outThroughput: common.CaseLevelNormal,
			outLatency:    common.CaseLevelNormal,
			outErrors:     common.CaseLevelNormal,
		})

	cases.Add(common.CaseImpactZero, common.CaseCategoryHealthy,
		"Healthy Load Scaling",
		"Proportional out/in scaling without latency or error growth",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelHigh,
			inThroughput:  common.CaseLevelHigh,
			inLatency:     common.CaseLevelNormal,
			inErrors:      common.CaseLevelNormal,
			appCPU:        common.CaseLevelNormal,
			appMem:        common.CaseLevelNormal,
			outRequests:   common.CaseLevelHigh,
			outThroughput: common.CaseLevelHigh,
			outLatency:    common.CaseLevelNormal,
			outErrors:     common.CaseLevelNormal,
		})

	cases.Add(common.CaseImpactZero, common.CaseCategoryHealthy,
		"Healthy Off-Peak Drop",
		"Proportional traffic decline with stable latencies",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelLow,
			inThroughput:  common.CaseLevelLow,
			inLatency:     common.CaseLevelNormal,
			inErrors:      common.CaseLevelNormal,
			appCPU:        common.CaseLevelNormal,
			appMem:        common.CaseLevelNormal,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelNormal,
			outErrors:     common.CaseLevelNormal,
		})

	cases.Add(common.CaseImpactZero, common.CaseCategoryHealthy,
		"Cache Hit Absorption",
		"High ingress with low egress and nominal latencies/errors",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelHigh,
			inThroughput:  common.CaseLevelHigh,
			inLatency:     common.CaseLevelLow,
			inErrors:      common.CaseLevelNormal,
			appCPU:        common.CaseLevelNormal,
			appMem:        common.CaseLevelNormal,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelNormal,
			outErrors:     common.CaseLevelNormal,
		})

	cases.Add(common.CaseImpactZero, common.CaseCategoryHealthy,
		"Ultra-Low Footprint Zero Idle",
		"Metrics fully functional with saturation floor near 0% under lightweight async load",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelNormal,
			inThroughput:  common.CaseLevelNormal,
			inLatency:     common.CaseLevelLow,
			inErrors:      common.CaseLevelLow,
			appCPU:        common.CaseLevelLow,
			appMem:        common.CaseLevelLow,
			outRequests:   common.CaseLevelNormal,
			outThroughput: common.CaseLevelNormal,
			outLatency:    common.CaseLevelLow,
			outErrors:     common.CaseLevelLow,
		})

	cases.Add(common.CaseImpactZero, common.CaseCategoryOperational,
		"Client Inactivity (Full Idle)",
		"All metrics idle down to baseline floor without errors",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelLow,
			inThroughput:  common.CaseLevelLow,
			inLatency:     common.CaseLevelLow,
			inErrors:      common.CaseLevelLow,
			appCPU:        common.CaseLevelLow,
			appMem:        common.CaseLevelLow,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelLow,
			outErrors:     common.CaseLevelLow,
		})

	cases.Add(common.CaseImpactZero, common.CaseCategoryOperational,
		"Async Queue / Worker Drain",
		"Zero ingress traffic with high CPU and high outbound traffic",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelLow,
			inThroughput:  common.CaseLevelLow,
			inLatency:     common.CaseLevelNormal,
			inErrors:      common.CaseLevelNormal,
			appCPU:        common.CaseLevelHigh,
			appMem:        common.CaseLevelNormal,
			outRequests:   common.CaseLevelHigh,
			outThroughput: common.CaseLevelHigh,
			outLatency:    common.CaseLevelNormal,
			outErrors:     common.CaseLevelNormal,
		})

	cases.Add(common.CaseImpactZero, common.CaseCategoryOperational,
		"Target Drainage / Rolling Deploy",
		"Clean linear decline of traffic without error spike during deployment cycle",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelLow,
			inThroughput:  common.CaseLevelLow,
			inLatency:     common.CaseLevelNormal,
			inErrors:      common.CaseLevelLow,
			appCPU:        common.CaseLevelLow,
			appMem:        common.CaseLevelLow,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelNormal,
			outErrors:     common.CaseLevelLow,
		})

	cases.Add(common.CaseImpactAverage, common.CaseCategoryDegraded,
		"App CPU Limit / Cgroup Throttle",
		"App CPU saturated while host CPU and memory remain normal",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelHigh,
			inThroughput:  common.CaseLevelHigh,
			inLatency:     common.CaseLevelHigh,
			inErrors:      common.CaseLevelHigh,
			appCPU:        common.CaseLevelHigh,
			appMem:        common.CaseLevelNormal,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelLow,
			outErrors:     common.CaseLevelLow,
		})

	cases.Add(common.CaseImpactAverage, common.CaseCategoryDegraded,
		"Edge Rejection / Fast Fail",
		"Inbound errors high while inbound latency drops to minimum",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelHigh,
			inThroughput:  common.CaseLevelNormal,
			inLatency:     common.CaseLevelLow,
			inErrors:      common.CaseLevelHigh,
			appCPU:        common.CaseLevelNormal,
			appMem:        common.CaseLevelNormal,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelLow,
			outErrors:     common.CaseLevelLow,
		})

	cases.Add(common.CaseImpactAverage, common.CaseCategoryDegraded,
		"Heavy Payload / Slowloris",
		"Inbound througput high with low requests and high memory saturation",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelLow,
			inThroughput:  common.CaseLevelHigh,
			inLatency:     common.CaseLevelHigh,
			inErrors:      common.CaseLevelHigh,
			appCPU:        common.CaseLevelNormal,
			appMem:        common.CaseLevelHigh,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelLow,
			outErrors:     common.CaseLevelLow,
		})

	cases.Add(common.CaseImpactAverage, common.CaseCategoryDegraded,
		"Fast Bypass / Regression Bug",
		"Inbound latency drops to zero and zero outbound calls",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelNormal,
			inThroughput:  common.CaseLevelNormal,
			inLatency:     common.CaseLevelLow,
			inErrors:      common.CaseLevelLow,
			appCPU:        common.CaseLevelLow,
			appMem:        common.CaseLevelLow,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelLow,
			outErrors:     common.CaseLevelLow,
		})

	cases.Add(common.CaseImpactAverage, common.CaseCategoryDegraded,
		"Egress Bandwidth Flooding",
		"Outbound throughput spikes while Outbound requests and saturation remain normal",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelNormal,
			inThroughput:  common.CaseLevelNormal,
			inLatency:     common.CaseLevelNormal,
			inErrors:      common.CaseLevelNormal,
			appCPU:        common.CaseLevelNormal,
			appMem:        common.CaseLevelNormal,
			outRequests:   common.CaseLevelNormal,
			outThroughput: common.CaseLevelNormal,
			outLatency:    common.CaseLevelHigh,
			outErrors:     common.CaseLevelNormal,
		})

	cases.Add(common.CaseImpactAverage, common.CaseCategoryDegraded,
		"GC Stop-The-World Freeze",
		"App memory pinned at high watermark with CPU spikes from GC threads",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelNormal,
			inThroughput:  common.CaseLevelNormal,
			inLatency:     common.CaseLevelHigh,
			inErrors:      common.CaseLevelNormal,
			appCPU:        common.CaseLevelHigh,
			appMem:        common.CaseLevelHigh,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelLow,
			outErrors:     common.CaseLevelLow,
		})

	cases.Add(common.CaseImpactAverage, common.CaseCategoryDegraded,
		"Client Disconnect / Timeout",
		"Inbound errors up with near-zero downstream impact",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelNormal,
			inThroughput:  common.CaseLevelLow,
			inLatency:     common.CaseLevelHigh,
			inErrors:      common.CaseLevelHigh,
			appCPU:        common.CaseLevelLow,
			appMem:        common.CaseLevelLow,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelLow,
			outErrors:     common.CaseLevelLow,
		})

	cases.Add(common.CaseImpactAverage, common.CaseCategoryDegraded,
		"App Memory Leak / OOM Thrash",
		"App memory hits cgroup limit causing kernel page reclamation thrashing",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelNormal,
			inThroughput:  common.CaseLevelNormal,
			inLatency:     common.CaseLevelHigh,
			inErrors:      common.CaseLevelHigh,
			appCPU:        common.CaseLevelNormal,
			appMem:        common.CaseLevelHigh,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelLow,
			outErrors:     common.CaseLevelLow,
		})

	cases.Add(common.CaseImpactAverage, common.CaseCategoryDegraded,
		"Hyper-Aggressive GC / Memory Starvation",
		"App memory pinned near 0% while App CPU is pinned at 100%",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelNormal,
			inThroughput:  common.CaseLevelNormal,
			inLatency:     common.CaseLevelHigh,
			inErrors:      common.CaseLevelNormal,
			appCPU:        common.CaseLevelHigh,
			appMem:        common.CaseLevelLow,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelNormal,
			outErrors:     common.CaseLevelNormal,
		})

	cases.Add(common.CaseImpactAverage, common.CaseCategoryDegraded,
		"Client Abort / Orphaned Compute",
		"High inbound errors while outbound traffic continues running normally",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelNormal,
			inThroughput:  common.CaseLevelNormal,
			inLatency:     common.CaseLevelHigh,
			inErrors:      common.CaseLevelHigh,
			appCPU:        common.CaseLevelHigh,
			appMem:        common.CaseLevelNormal,
			outRequests:   common.CaseLevelHigh,
			outThroughput: common.CaseLevelHigh,
			outLatency:    common.CaseLevelNormal,
			outErrors:     common.CaseLevelNormal,
		})

	cases.Add(common.CaseImpactAverage, common.CaseCategoryDegraded,
		"Poison Pill / DLQ Redrive Loop",
		"Zero inbound traffic with high CPU and surging outbound retry errors",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelLow,
			inThroughput:  common.CaseLevelLow,
			inLatency:     common.CaseLevelNormal,
			inErrors:      common.CaseLevelNormal,
			appCPU:        common.CaseLevelHigh,
			appMem:        common.CaseLevelHigh,
			outRequests:   common.CaseLevelHigh,
			outThroughput: common.CaseLevelHigh,
			outLatency:    common.CaseLevelLow,
			outErrors:     common.CaseLevelHigh,
		})

	cases.Add(common.CaseImpactAverage, common.CaseCategoryOperational,
		"Circuit Breaker Fallback",
		"Outbound completely stopped but inbound returns fast response",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelHigh,
			inThroughput:  common.CaseLevelNormal,
			inLatency:     common.CaseLevelLow,
			inErrors:      common.CaseLevelNormal,
			appCPU:        common.CaseLevelNormal,
			appMem:        common.CaseLevelNormal,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelLow,
			outErrors:     common.CaseLevelLow,
		})

	cases.Add(common.CaseImpactSevere, common.CaseCategoryDegraded,
		"Downstream / Backend Stall",
		"Outbound latency/errors surge and backpressure into ingress",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelHigh,
			inThroughput:  common.CaseLevelHigh,
			inLatency:     common.CaseLevelHigh,
			inErrors:      common.CaseLevelHigh,
			appCPU:        common.CaseLevelNormal,
			appMem:        common.CaseLevelNormal,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelHigh,
			outErrors:     common.CaseLevelHigh,
		})

	cases.Add(common.CaseImpactSevere, common.CaseCategoryDegraded,
		"Thread Deadlock / Pool Hang",
		"Extreme inbound latency with zero CPU and no errors",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelHigh,
			inThroughput:  common.CaseLevelNormal,
			inLatency:     common.CaseLevelHigh,
			inErrors:      common.CaseLevelNormal,
			appCPU:        common.CaseLevelLow,
			appMem:        common.CaseLevelNormal,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelLow,
			outErrors:     common.CaseLevelLow,
		})

	cases.Add(common.CaseImpactSevere, common.CaseCategoryDegraded,
		"Retry Amplification Storm",
		"Out requests to In requests ratio spikes far above historical norm",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelNormal,
			inThroughput:  common.CaseLevelNormal,
			inLatency:     common.CaseLevelHigh,
			inErrors:      common.CaseLevelHigh,
			appCPU:        common.CaseLevelHigh,
			appMem:        common.CaseLevelNormal,
			outRequests:   common.CaseLevelHigh,
			outThroughput: common.CaseLevelHigh,
			outLatency:    common.CaseLevelHigh,
			outErrors:     common.CaseLevelHigh,
		})

	cases.Add(common.CaseImpactSevere, common.CaseCategoryDegraded,
		"Network Partition / TCP Blackhole",
		"Outbound attempts stay up while outbound timeouts explode",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelNormal,
			inThroughput:  common.CaseLevelNormal,
			inLatency:     common.CaseLevelHigh,
			inErrors:      common.CaseLevelHigh,
			appCPU:        common.CaseLevelNormal,
			appMem:        common.CaseLevelNormal,
			outRequests:   common.CaseLevelNormal,
			outThroughput: common.CaseLevelNormal,
			outLatency:    common.CaseLevelHigh,
			outErrors:     common.CaseLevelHigh,
		})

	cases.Add(common.CaseImpactSevere, common.CaseCategoryDegraded,
		"App OOM-Kill CrashLoop",
		"App memory drops to near 0% after 100% breach; crash loop restarts",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelNormal,
			inThroughput:  common.CaseLevelNormal,
			inLatency:     common.CaseLevelHigh,
			inErrors:      common.CaseLevelHigh,
			appCPU:        common.CaseLevelLow,
			appMem:        common.CaseLevelLow,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelLow,
			outErrors:     common.CaseLevelLow,
		})

	cases.Add(common.CaseImpactSevere, common.CaseCategoryDegraded,
		"Host Kernel OOM Lockup",
		"Host memory pinned at 100%; total freeze",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelNormal,
			inThroughput:  common.CaseLevelNormal,
			inLatency:     common.CaseLevelHigh,
			inErrors:      common.CaseLevelHigh,
			appCPU:        common.CaseLevelHigh,
			appMem:        common.CaseLevelNormal,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelHigh,
			outErrors:     common.CaseLevelHigh,
		})

	cases.Add(common.CaseImpactSevere, common.CaseCategoryDegraded,
		"Zombie Worker / Cold Init Deadlock",
		"App memory flat near 0% with 0% CPU; incoming requests fail instantly",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelNormal,
			inThroughput:  common.CaseLevelNormal,
			inLatency:     common.CaseLevelLow,
			inErrors:      common.CaseLevelHigh,
			appCPU:        common.CaseLevelLow,
			appMem:        common.CaseLevelLow,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelLow,
			outErrors:     common.CaseLevelLow,
		})

	cases.Add(common.CaseImpactSevere, common.CaseCategoryDegraded,
		"FD / Ephemeral Port Exhaustion",
		"Fast failure on inbound/outbound connection creation with normal CPU/memory",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelNormal,
			inThroughput:  common.CaseLevelNormal,
			inLatency:     common.CaseLevelLow,
			inErrors:      common.CaseLevelHigh,
			appCPU:        common.CaseLevelNormal,
			appMem:        common.CaseLevelNormal,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelLow,
			outErrors:     common.CaseLevelHigh,
		})

	cases.Add(common.CaseImpactSevere, common.CaseCategoryDegraded,
		"DNS Resolution Outage",
		"Outbound traffic drops with fast DNS resolution failures; ingress times out",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelNormal,
			inThroughput:  common.CaseLevelNormal,
			inLatency:     common.CaseLevelHigh,
			inErrors:      common.CaseLevelHigh,
			appCPU:        common.CaseLevelLow,
			appMem:        common.CaseLevelNormal,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelLow,
			outErrors:     common.CaseLevelHigh,
		})

	cases.Add(common.CaseImpactSevere, common.CaseCategoryDegraded,
		"Cloud Hypervisor Steal / Throttling",
		"Latency surges despite zero App/Host CPU usage; hypervisor steal time pinned",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelNormal,
			inThroughput:  common.CaseLevelNormal,
			inLatency:     common.CaseLevelHigh,
			inErrors:      common.CaseLevelHigh,
			appCPU:        common.CaseLevelLow,
			appMem:        common.CaseLevelNormal,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelLow,
			outErrors:     common.CaseLevelLow,
		})

	cases.Add(common.CaseImpactSevere, common.CaseCategoryOperational,
		"Unobservable Bottleneck (Telemetry Dropout)",
		"Severe inbound queueing and outbound collapse while saturation is entirely unknown",
		ApplicationCasePattern{
			inRequests:    common.CaseLevelHigh,
			inThroughput:  common.CaseLevelHigh,
			inLatency:     common.CaseLevelHigh,
			inErrors:      common.CaseLevelHigh,
			appCPU:        common.CaseLevelUnknown,
			appMem:        common.CaseLevelUnknown,
			outRequests:   common.CaseLevelLow,
			outThroughput: common.CaseLevelLow,
			outLatency:    common.CaseLevelLow,
			outErrors:     common.CaseLevelLow,
		})

	return cases
}

// ApplicationCaseVerdict

func (acv *ApplicationCaseVerdict) Name() string {
	return acv.acase.name
}

func (acv *ApplicationCaseVerdict) Description() string {
	return acv.acase.description
}

func (acv *ApplicationCaseVerdict) Category() common.CaseCategory {
	return acv.acase.impact
}

func (acv *ApplicationCaseVerdict) Impact() common.CaseImpact {
	return acv.acase.category
}

func (acv *ApplicationCaseVerdict) Score() int {
	return acv.score
}

// ApplicationTrafficValues

func (tvs ApplicationTrafficValues) Sum() (common.Traffic, bool) {
	tot := 0.0
	hasValid := false
	for _, v := range tvs {
		if v != nil {
			tot += *v
			hasValid = true
		}
	}
	return tot, hasValid
}

// ApplicationFramePoint

func (fp *ApplicationFramePoint) Timestamp() time.Time {
	return fp.timestamp
}

func (fp *ApplicationFramePoint) Value() float64 {
	return fp.value
}

func (fp *ApplicationFramePoint) Max() float64 {
	return fp.max
}

func (fp *ApplicationFramePoint) Min() float64 {
	return fp.min
}

func (fp *ApplicationFramePoint) Median() float64 {
	return fp.med
}

func NewApplicationFramePoint(timestamp time.Time, value, min, max, med float64) *ApplicationFramePoint {

	return &ApplicationFramePoint{
		timestamp: timestamp,
		value:     value,
		max:       max,
		min:       min,
		med:       med,
	}
}

// ApplicationFramePoints

func (fp *ApplicationFramePoints) IsEmpty() bool {

	return fp.inRequests == nil &&
		fp.inThroughput == nil &&
		fp.inLatency == nil &&
		fp.inErrors == nil &&
		fp.outRequests == nil &&
		fp.outThroughput == nil &&
		fp.outLatency == nil &&
		fp.outErrors == nil &&
		fp.appCPU == nil &&
		fp.appMem == nil
}

func (fp *ApplicationFramePoints) InRequets() *ApplicationFramePoint {
	return fp.inRequests
}

func (fp *ApplicationFramePoints) InThroughput() *ApplicationFramePoint {
	return fp.inThroughput
}

func (fp *ApplicationFramePoints) InLatency() *ApplicationFramePoint {
	return fp.inLatency
}

func (fp *ApplicationFramePoints) InErrors() *ApplicationFramePoint {
	return fp.inErrors
}

func (fp *ApplicationFramePoints) OutRequets() *ApplicationFramePoint {
	return fp.outRequests
}

func (fp *ApplicationFramePoints) OutThroughput() *ApplicationFramePoint {
	return fp.outThroughput
}

func (fp *ApplicationFramePoints) OutLatency() *ApplicationFramePoint {
	return fp.outLatency
}

func (fp *ApplicationFramePoints) OutErrors() *ApplicationFramePoint {
	return fp.outErrors
}

func (fp *ApplicationFramePoints) CPU() *ApplicationFramePoint {
	return fp.appCPU
}

func (fp *ApplicationFramePoints) Memory() *ApplicationFramePoint {
	return fp.appMem
}

// ApplicationFrame

func (af *ApplicationFrame) Valid() bool {

	if af.stamp == 0 {
		return false
	}
	return true
}

func (af *ApplicationFrame) Stamp() common.Stamp {
	return af.stamp
}

func (af *ApplicationFrame) Begin() common.Stamp {
	return af.begin
}

func (af *ApplicationFrame) End() common.Stamp {
	return af.end
}

func (af *ApplicationFrame) Hosts() []common.Hash {
	return af.hosts
}

func (af *ApplicationFrame) Outgoings() []common.Hash {
	return af.outgoings
}

func (af *ApplicationFrame) Hash() common.Hash {
	return af.hash
}

func (af *ApplicationFrame) Name() string {
	return af.name
}

func (af *ApplicationFrame) Kind() string {
	return af.kind
}

func (af *ApplicationFrame) Dimension() string {
	return af.dimension
}

func NewApplicationFrame(name string, stamp common.Stamp, signal *common.ApplicationSignal, kind, dimension string, hosts []common.Hash) *ApplicationFrame {

	r := &ApplicationFrame{
		//
		name:      name,
		hash:      signal.Hash(),
		kind:      kind,
		dimension: dimension,
		hosts:     hosts,
		outgoings: signal.Outgoings(hosts),
		//
		stamp: stamp,
		begin: stamp,
		end:   stamp,
		//
		inRequests:   signal.IncomingRequests(hosts),
		inThroughput: signal.IncomingThroughput(hosts),
		inLatency:    signal.IncomingLatency(hosts),
		inErrors:     signal.IncomingErrors(hosts),
		//
		appCPU: signal.SaturationCPU(hosts),
		appMem: signal.SaturationMemory(hosts),
		//
		outRequests:   signal.OutgoingRequests(hosts),
		outThroughput: signal.OutgoingThroughput(hosts),
		outLatency:    signal.OutgoingLatency(hosts),
		outErrors:     signal.OutgoingErrors(hosts),
	}
	return r
}

// ApplicationTrafficSlots

func (ss *ApplicationTrafficSlots) Fit(samples []ApplicationTrafficValues) {

	volMap := make(map[common.TrafficKind]common.Traffic)
	for _, s := range samples {
		for k, v := range s {
			if v != nil {
				volMap[k] += *v
			}
		}
	}

	// Initialize KeyToSlot and SlotToKey if they haven't been fitted yet
	if ss.KeyToSlot == nil {
		ss.KeyToSlot = make(map[common.TrafficKind]int)
	}
	if ss.SlotToKey == nil {
		ss.SlotToKey = make([]common.TrafficKind, ss.MaxSlots)
	}

	// Identify already existing keys to preserve their slots
	existingKeys := make(map[common.TrafficKind]bool)
	for _, k := range ss.SlotToKey {
		var zeroKey common.TrafficKind
		if k != zeroKey {
			existingKeys[k] = true
		}
	}

	// Convert volMap to a slice of key-value pairs for sorting new keys
	type kv struct {
		k common.TrafficKind
		v float64
	}
	var newPairs []kv
	for k, v := range volMap {
		if !existingKeys[k] {
			newPairs = append(newPairs, kv{k, v})
		}
	}

	// Sort new unmapped keys by volume in descending order
	sort.Slice(newPairs, func(i, j int) bool {
		return newPairs[i].v > newPairs[j].v
	})

	// Assign new keys to remaining free slots up to MaxSlots
	var zeroKey common.TrafficKind
	for _, p := range newPairs {
		slotIdx := -1
		for i := 0; i < ss.MaxSlots; i++ {
			if ss.SlotToKey[i] == zeroKey { // Empty slot found
				slotIdx = i
				break
			}
		}

		// If no free slots left, stop mapping new keys
		if slotIdx == -1 {
			break
		}

		ss.SlotToKey[slotIdx] = p.k
		ss.KeyToSlot[p.k] = slotIdx
	}

	ss.IsFitted = true
}

func (ss *ApplicationTrafficSlots) VectorizeTraffic(avs ApplicationTrafficValues, useMaxForTotal bool, medians []float64) ([]float64, []bool) {

	vec := make([]float64, ss.MaxSlots+2)
	valid := make([]bool, ss.MaxSlots+2)
	otherIdx := ss.MaxSlots
	totalIdx := ss.MaxSlots + 1

	for k, v := range avs {
		if v == nil {
			continue
		}

		value := *v
		if useMaxForTotal {
			if !valid[totalIdx] || value > vec[totalIdx] {
				vec[totalIdx] = value
			}
		} else {
			vec[totalIdx] += value
		}
		valid[totalIdx] = true

		if slot, ok := ss.KeyToSlot[k]; ok {
			if useMaxForTotal {
				if !valid[slot] || value > vec[slot] {
					vec[slot] = value
				}
			} else {
				vec[slot] += value
			}
			valid[slot] = true
		} else {
			if useMaxForTotal {
				if !valid[otherIdx] || value > vec[otherIdx] {
					vec[otherIdx] = value
				}
			} else {
				vec[otherIdx] += value
			}
			valid[otherIdx] = true
		}
	}

	if len(medians) == len(vec) {
		for i := range vec {
			if !valid[i] {
				vec[i] = medians[i]
			}
		}
	}

	return vec, valid
}

func NewApplicationTrafficSlots(maxSlots int) *ApplicationTrafficSlots {

	return &ApplicationTrafficSlots{
		MaxSlots:  maxSlots,
		KeyToSlot: make(map[common.TrafficKind]int),
		SlotToKey: make([]common.TrafficKind, maxSlots),
	}
}

// ApplicationProfiler

func (ap *ApplicationProfiler) TimeWindowKey(t time.Time, kind common.ForestProfilerKind) (int, float64) {

	t = t.UTC()
	tm := int(t.Weekday())*24*60 + t.Hour()*60 + t.Minute()
	tms := float64(t.Weekday())*24*60 + float64(t.Hour())*60 + float64(t.Minute()) + float64(t.Second())/60.0
	switch kind {
	case common.ForestProfilerKindDay:
		return int(t.Weekday()), float64(int(t.Weekday()) / 1.0)
	case common.ForestProfilerKindHour:
		return tm / 60, tms / 60.0
	case common.ForestProfilerKind30Minutes:
		return tm / 30, tms / 30.0
	case common.ForestProfilerKind15Minutes:
		tm = int(t.Weekday())*24*60 + t.Hour()*60 + t.Minute()
		return tm / 15, tms / 15.0
	case common.ForestProfilerKind10Minutes:
		return tm / 10, tms / 10.0
	case common.ForestProfilerKind5Minutes:
		return tm / 5, tms / 5.0
	case common.ForestProfilerKindMinute:
		return tm, tms
	}
	return tm, tms
}

func (ap *ApplicationProfiler) Percentile(sorted []float64, p float64) float64 {
	idx := p * float64(len(sorted)-1)
	l := int(math.Floor(idx))
	u := int(math.Ceil(idx))
	w := idx - float64(l)
	return sorted[l]*(1.0-w) + sorted[u]*w
}

func (ap *ApplicationProfiler) FilledCount() int {

	cnt := 0
	for idx := range ap.Buckets {
		if len(ap.Buckets[idx]) > 0 {
			cnt = cnt + 1
		}
	}
	return cnt
}

func (ap *ApplicationProfiler) Fit(stamps []common.Stamp, matrix [][]float64) {

	if len(matrix) == 0 || len(matrix) != len(stamps) {
		return
	}
	numCols := len(matrix[0])
	bucketSize := len(ap.Buckets)

	bucketData := make([][][]float64, bucketSize)
	for b := range bucketData {
		bucketData[b] = make([][]float64, numCols)
	}

	for row := 0; row < len(matrix); row++ {
		t := common.StampToTime(stamps[row])
		b, _ := ap.TimeWindowKey(t, ap.Kind)

		if b < 0 || b >= bucketSize {
			continue
		}

		for col := 0; col < numCols; col++ {
			bucketData[b][col] = append(bucketData[b][col], matrix[row][col])
		}
	}

	for b := 0; b < bucketSize; b++ {

		newVals := bucketData[b][0]
		if len(newVals) == 0 {
			continue
		}

		for col := 0; col < numCols; col++ {

			vals := bucketData[b][col]
			if len(vals) == 0 {
				continue
			}

			if len(ap.Buckets[b]) == 0 {
				ap.Buckets[b] = make([]*ApplicationFeatureStats, numCols)
			}

			sort.Float64s(vals)

			q1 := ap.Percentile(vals, 0.25)
			med := ap.Percentile(vals, 0.50)
			q3 := ap.Percentile(vals, 0.75)
			iqr := q3 - q1

			if iqr == 0 {
				iqr = med * 0.05
				if iqr == 0 {
					iqr = 1.0
				}
			}

			ap.Buckets[b][col] = &ApplicationFeatureStats{
				Median: med,
				Q1:     q1,
				Q3:     q3,
				IQR:    iqr,
			}
		}
	}
}

func (ap *ApplicationProfiler) getLimits(ms float64, col int, val float64, saturation bool) (float64, float64, float64) {

	bucketSize := len(ap.Buckets)
	if bucketSize > 0 {
		floatIdx := ms

		idx1 := int(math.Floor(floatIdx)) % bucketSize
		idx2 := (idx1 + 1) % bucketSize // next bucket

		frac := floatIdx - math.Floor(floatIdx)

		if len(ap.Buckets[idx1]) > col && len(ap.Buckets[idx2]) > col {
			st1 := ap.Buckets[idx1][col]
			st2 := ap.Buckets[idx2][col]

			med := st1.Median*(1-frac) + st2.Median*frac
			q1 := st1.Q1*(1-frac) + st2.Q1*frac
			q3 := st1.Q3*(1-frac) + st2.Q3*frac
			iqr := st1.IQR*(1-frac) + st2.IQR*frac

			upper := q3 + (ap.K * iqr)
			lower := q1 - (ap.K * iqr)

			if lower < 0 {
				lower = 0
			}
			if saturation && upper > 100 {
				upper = 100
			}
			return upper, lower, med
		}
	}

	if val != 0 {
		absVal := math.Abs(val * ap.K)
		upper := val + absVal
		if saturation && upper > 100 {
			upper = 100
		}
		lower := val - absVal
		return upper, lower, val
	}
	return 1.0, 0.0, 0.5
}

func (ap *ApplicationProfiler) getLimitsWithShifts(t time.Time, col int, val float64, saturation bool, shiftWeights []common.ForestShiftWeight) (float64, float64, float64) {

	bucketSize := len(ap.Buckets)
	if len(shiftWeights) == 0 || bucketSize == 0 {
		_, ms := ap.TimeWindowKey(t, ap.Kind)
		return ap.getLimits(ms, col, val, saturation)
	}

	var sumUpper, sumLower, sumMed, totalActiveWeight float64

	for _, sw := range shiftWeights {
		shiftedTime := t.Add(-sw.Shift)
		_, ms := ap.TimeWindowKey(shiftedTime, ap.Kind)

		floatIdx := ms
		idx1 := int(math.Floor(floatIdx)) % bucketSize
		idx2 := (idx1 + 1) % bucketSize

		// STRICT CHECK: Both adjacent buckets must have valid stats for safe interpolation.
		// This safely handles early days when 7d or 14d historical windows are completely unpopulated.
		hasData := len(ap.Buckets[idx1]) > col && ap.Buckets[idx1][col] != nil &&
			len(ap.Buckets[idx2]) > col && ap.Buckets[idx2][col] != nil

		if hasData {
			upper, lower, med := ap.getLimits(ms, col, val, saturation)

			sumUpper += upper * sw.Weight
			sumLower += lower * sw.Weight
			sumMed += med * sw.Weight
			totalActiveWeight += sw.Weight
		}
		// If 14 days back points to a time before the app existed,
		// it fails this check, gets skipped safely, and weights re-normalize.
	}

	// Ultimate fallback if all historical shifts (e.g., 7d, 14d) lack data (e.g. Day 1 of deployment)
	if totalActiveWeight == 0 {
		_, ms := ap.TimeWindowKey(t, ap.Kind)
		return ap.getLimits(ms, col, val, saturation)
	}

	return sumUpper / totalActiveWeight, sumLower / totalActiveWeight, sumMed / totalActiveWeight
}

func (ap *ApplicationProfiler) Classify(t time.Time, col int, val float64, isAnomaly, isValid, isSaturation bool, shiftWeights []common.ForestShiftWeight) common.CaseLevel {

	if !isValid {
		return common.CaseLevelUnknown
	}

	bucketSize := len(ap.Buckets)
	if bucketSize == 0 {
		return common.CaseLevelUnknown
	}

	max, min, med := ap.getLimitsWithShifts(t, col, val, isSaturation, shiftWeights)

	if val > max {
		return common.CaseLevelHigh
	}
	if val < min {
		return common.CaseLevelLow
	}
	if isAnomaly {
		if val > med {
			return common.CaseLevelHigh
		}
		return common.CaseLevelLow
	}
	return common.CaseLevelNormal
}

func NewApplicationProfiler(k float64, kind common.ForestProfilerKind) *ApplicationProfiler {

	size := 0
	switch kind {
	case common.ForestProfilerKindDay:
		size = 7
	case common.ForestProfilerKindHour:
		size = 7 * 24
	case common.ForestProfilerKind30Minutes:
		size = 7 * 24 * 2
	case common.ForestProfilerKind15Minutes:
		size = 7 * 24 * 4
	case common.ForestProfilerKind10Minutes:
		size = 7 * 24 * 6
	case common.ForestProfilerKind5Minutes:
		size = 7 * 24 * 12
	case common.ForestProfilerKindMinute:
		size = 7 * 24 * 60
	}
	return &ApplicationProfiler{
		Buckets: make([][]*ApplicationFeatureStats, size),
		K:       k,
		Kind:    kind,
	}
}

// ApplicationEngine

func (ae *ApplicationEngine) Name() string {
	return "ForestApplicationEngine"
}

func (ae *ApplicationEngine) Ident() string {
	return ae.ident
}

func (ae *ApplicationEngine) Hosts() []common.Hash {
	return ae.hosts
}

func (ae *ApplicationEngine) getMedians(profiler *ApplicationProfiler, t time.Time, startIdx, count int) []float64 {

	meds := make([]float64, count)
	b, _ := profiler.TimeWindowKey(t, profiler.Kind)
	if len(profiler.Buckets[b]) < startIdx+count {
		return meds
	}
	for i := 0; i < count; i++ {
		meds[i] = profiler.Buckets[b][startIdx+i].Median
	}
	return meds
}

func (ae *ApplicationEngine) extractTimeVectors(t time.Time) []float64 {

	t = t.UTC()

	m := float64(t.Minute())
	h := float64(t.Hour()) + m/60.0
	wd := float64(t.Weekday()) + h/24.0
	md := float64(t.Day() - 1)

	twoPi := 2.0 * math.Pi

	return []float64{
		math.Sin(twoPi * m / 60.0), math.Cos(twoPi * m / 60.0), // Minute of hour (0-59)
		math.Sin(twoPi * h / 24.0), math.Cos(twoPi * h / 24.0), // Hour of day (0-23)
		math.Sin(twoPi * wd / 7.0), math.Cos(twoPi * wd / 7.0), // Weekday (0-6)
		math.Sin(twoPi * md / 31.0), math.Cos(twoPi * md / 31.0), // Day of month (1-31)
	}
}

func (ae *ApplicationEngine) weeklyMinuteKey(t time.Time) int {

	t = t.UTC()

	weekday := int(t.Weekday()) // Sunday = 0, Monday = 1, ..., Saturday = 6
	hour := t.Hour()            // 0 - 23
	minute := t.Minute()        // 0 - 59

	return (weekday * 24 * 60) + (hour * 60) + minute
}

type ApplicationEngineVectors struct {
	time                                                                            time.Time
	bucket                                                                          int
	minutes                                                                         float64
	inVec, satVec, outVec                                                           []float64
	inValid, satValid, outValid                                                     []bool
	inReqIdx, inThruIdx, inLatIdx, inErrIdx                                         int
	appCPUIdx, appMemIdx                                                            int
	outReqIdx, outThruIdx, outLatIdx, outErrIdx, flowReqIdx, flowThruIdx, latDivIdx int
}

func (ae *ApplicationEngine) extractVectors(t time.Time, frame *ApplicationFrame) (vectors ApplicationEngineVectors) {

	t = t.UTC()
	vectors.time = t
	timeVec := ae.extractTimeVectors(t)

	inSlotWidth := ae.inReqSlots.MaxSlots + 2

	inReqMeds := ae.getMedians(ae.inProfiler, t, 0, inSlotWidth)
	inThruMeds := ae.getMedians(ae.inProfiler, t, inSlotWidth, inSlotWidth)

	inReqSlots, inReqVal := ae.inReqSlots.VectorizeTraffic(frame.inRequests, false, inReqMeds)
	vectors.inErrIdx = len(inReqSlots) - 1

	inThruSlots, inThruVal := ae.inThruSlots.VectorizeTraffic(frame.inThroughput, false, inThruMeds)
	vectors.inThruIdx = len(inReqSlots) + len(inThruSlots) - 1

	vectors.inLatIdx = vectors.inThruIdx + 1
	vectors.inErrIdx = vectors.inLatIdx + 1

	b, m := ae.inProfiler.TimeWindowKey(t, ae.inProfiler.Kind)
	vectors.bucket = b
	vectors.minutes = m

	inLatValid := frame.inLatency != nil
	inLat := 0.0
	if inLatValid {
		inLat = *frame.inLatency
	}
	if !inLatValid && len(ae.inProfiler.Buckets[b]) > vectors.inLatIdx {
		inLat = ae.inProfiler.Buckets[b][vectors.inLatIdx].Median
	}

	inErrValid := frame.inErrors != nil
	inErr := 0.0
	if inErrValid {
		inErr = *frame.inErrors
	}
	if !inErrValid && len(ae.inProfiler.Buckets[b]) > vectors.inErrIdx {
		inErr = ae.inProfiler.Buckets[b][vectors.inErrIdx].Median
	}

	vectors.inVec = append(vectors.inVec, inReqSlots...)
	vectors.inVec = append(vectors.inVec, inThruSlots...)
	vectors.inVec = append(vectors.inVec, inLat, inErr)
	vectors.inVec = append(vectors.inVec, timeVec...)

	vectors.inValid = append(vectors.inValid, inReqVal...)
	vectors.inValid = append(vectors.inValid, inThruVal...)
	vectors.inValid = append(vectors.inValid, inLatValid, inErrValid)
	for i := 0; i < len(timeVec); i++ {
		vectors.inValid = append(vectors.inValid, true) // Time is always valid
	}

	vectors.appCPUIdx = 0
	appCPUValid := frame.appCPU != nil
	appCPU := 0.0
	if appCPUValid {
		appCPU = *frame.appCPU
	}
	if !appCPUValid && len(ae.satProfiler.Buckets[b]) > vectors.appCPUIdx {
		appCPU = ae.satProfiler.Buckets[b][vectors.appCPUIdx].Median
	}

	vectors.appMemIdx = vectors.appCPUIdx + 1
	appMemValid := frame.appMem != nil
	appMem := 0.0
	if appMemValid {
		appMem = *frame.appMem
	}
	if !appMemValid && len(ae.satProfiler.Buckets[b]) > vectors.appMemIdx {
		appMem = ae.satProfiler.Buckets[b][vectors.appMemIdx].Median
	}

	vectors.satVec = []float64{appCPU, appMem}
	vectors.satVec = append(vectors.satVec, timeVec...)

	vectors.satValid = []bool{appCPUValid, appMemValid}
	for i := 0; i < len(timeVec); i++ {
		vectors.satValid = append(vectors.satValid, true) // Time is always valid
	}

	outSlotWidth := ae.outReqSlots.MaxSlots + 2

	outReqMeds := ae.getMedians(ae.outProfiler, t, 0, outSlotWidth)
	outThruMeds := ae.getMedians(ae.outProfiler, t, outSlotWidth, outSlotWidth)

	outReqSlots, outReqVal := ae.outReqSlots.VectorizeTraffic(frame.outRequests, false, outReqMeds)
	vectors.outReqIdx = len(outReqSlots) - 1

	outThruSlots, outThruVal := ae.outThruSlots.VectorizeTraffic(frame.outThroughput, false, outThruMeds)
	vectors.outThruIdx = len(outReqSlots) + len(outThruSlots) - 1

	vectors.outLatIdx = vectors.outThruIdx + 1
	vectors.outErrIdx = vectors.outLatIdx + 1

	outLatValid := frame.outLatency != nil
	outLat := 0.0
	if outLatValid {
		outLat = *frame.outLatency
	}
	if !outLatValid && len(ae.outProfiler.Buckets[b]) > vectors.outLatIdx {
		outLat = ae.outProfiler.Buckets[b][vectors.outLatIdx].Median
	}

	outErrValid := frame.outErrors != nil
	outErr := 0.0
	if outErrValid {
		outErr = *frame.outErrors
	}
	if !outErrValid && len(ae.outProfiler.Buckets[b]) > vectors.outErrIdx {
		outErr = ae.outProfiler.Buckets[b][vectors.outErrIdx].Median
	}

	inReqSum, inReqKnown := frame.inRequests.Sum()
	outReqSum, outReqKnown := frame.outRequests.Sum()
	vectors.flowReqIdx = vectors.outErrIdx + 1
	flowReqValid := false
	flowReqRatio := 0.0
	if inReqKnown && outReqKnown && inReqSum > 0 {
		flowReqValid = true
		flowReqRatio = outReqSum / inReqSum
	} else if len(ae.outProfiler.Buckets[b]) > vectors.flowReqIdx {
		flowReqRatio = ae.outProfiler.Buckets[b][vectors.flowReqIdx].Median
	}

	inThruSum, inThruKnown := frame.inThroughput.Sum()
	outThruSum, outThruKnown := frame.outThroughput.Sum()
	vectors.flowThruIdx = vectors.flowReqIdx + 1
	flowThruValid := false
	flowThruRatio := 0.0
	if inThruKnown && outThruKnown && inThruSum > 0 {
		flowThruValid = true
		flowThruRatio = outThruSum / inThruSum
	} else if len(ae.outProfiler.Buckets[b]) > vectors.flowThruIdx {
		flowThruRatio = ae.outProfiler.Buckets[b][vectors.flowThruIdx].Median
	}

	vectors.latDivIdx = vectors.flowThruIdx + 1
	latDivValid := false
	latDiv := 0.0
	if inLatValid && outLatValid {
		latDivValid = true
		latDiv = inLat - outLat
	} else if len(ae.outProfiler.Buckets[b]) > vectors.latDivIdx {
		latDiv = ae.outProfiler.Buckets[b][vectors.latDivIdx].Median
	}

	vectors.outVec = append(vectors.outVec, outReqSlots...)
	vectors.outVec = append(vectors.outVec, outThruSlots...)
	vectors.outVec = append(vectors.outVec, outLat, outErr)
	vectors.outVec = append(vectors.outVec, flowReqRatio, flowThruRatio, latDiv)
	vectors.outVec = append(vectors.outVec, timeVec...)

	vectors.outValid = append(vectors.outValid, outReqVal...)
	vectors.outValid = append(vectors.outValid, outThruVal...)
	vectors.outValid = append(vectors.outValid, outLatValid, outErrValid)
	vectors.outValid = append(vectors.outValid, flowReqValid, flowThruValid, latDivValid)
	for i := 0; i < len(timeVec); i++ {
		vectors.outValid = append(vectors.outValid, true) // Time is always valid
	}

	return vectors
}

func (ae *ApplicationEngine) splitTimesData(from, first, last common.Stamp) (tL, tR []common.Stamp, inL, satL, outL, inR, satR, outR [][]float64) {

	lstamps := len(ae.stamps)
	if lstamps != len(ae.inData) ||
		lstamps != len(ae.satData) ||
		lstamps != len(ae.outData) {
		return tL, tR, inL, satL, outL, inR, satR, outR
	}

	for k, stamp := range ae.stamps {

		// skip outdated data
		if stamp < from {
			continue
		}

		// add only data outside of time limits
		if stamp < first {
			inL = append(inL, ae.inData[k])
			satL = append(satL, ae.satData[k])
			outL = append(outL, ae.outData[k])
			tL = append(tL, stamp)
		} else if stamp > last {
			inR = append(inR, ae.inData[k])
			satR = append(satR, ae.satData[k])
			outR = append(outR, ae.outData[k])
			tR = append(tR, stamp)
		}
	}
	return tL, tR, inL, satL, outL, inR, satR, outR
}

func (ae *ApplicationEngine) Train(frames []*ApplicationFrame, limits common.DataSourceDataLimits) error {

	if len(frames) == 0 {
		return nil
	}

	var inReq, inThru []ApplicationTrafficValues
	var outReq, outThru []ApplicationTrafficValues

	// sort frames by time stamp
	slices.SortFunc(frames, func(a *ApplicationFrame, b *ApplicationFrame) int {
		return cmp.Compare(a.Stamp(), b.Stamp())
	})

	// find frames which are new
	newFrames := []*ApplicationFrame{}
	for _, f := range frames {

		if slices.Contains(ae.stamps, f.stamp) {
			continue
		}
		newFrames = append(newFrames, f)
		inReq = append(inReq, f.inRequests)
		inThru = append(inThru, f.inThroughput)
		outReq = append(outReq, f.outRequests)
		outThru = append(outThru, f.outThroughput)
	}

	ae.inReqSlots.Fit(inReq)
	ae.inThruSlots.Fit(inThru)
	ae.outReqSlots.Fit(outReq)
	ae.outThruSlots.Fit(outThru)

	// split data if new frames are inside it, clean up old data
	first := frames[0].stamp
	last := frames[len(frames)-1].stamp
	tL, tR, inL, satL, outL, inR, satR, outR := ae.splitTimesData(limits.From(), first, last)

	// find out vectors from new frames
	stamps := []common.Stamp{}
	inData := [][]float64{}
	satData := [][]float64{}
	outData := [][]float64{}
	hosts := []common.Hash{}

	for _, f := range newFrames {

		t := common.StampToTime(f.stamp)

		vectors := ae.extractVectors(t, f)
		stamps = append(stamps, f.stamp)
		inData = append(inData, vectors.inVec)
		satData = append(satData, vectors.satVec)
		outData = append(outData, vectors.outVec)

		key := ae.weeklyMinuteKey(t)
		if !slices.Contains(ae.minutes, key) {
			ae.minutes = append(ae.minutes, key)
		}
		hosts = append(hosts, f.hosts...)
	}
	ae.hosts = common.Unique(hosts)

	// assign old-splitted and new data
	ae.stamps = append(tL, stamps...)
	ae.stamps = append(ae.stamps, tR...)

	ae.inData = append(inL, inData...)
	ae.inData = append(ae.inData, inR...)

	ae.satData = append(satL, satData...)
	ae.satData = append(ae.satData, satR...)

	ae.outData = append(outL, outData...)
	ae.outData = append(ae.outData, outR...)

	// train on final data (old + new)
	ae.inForest.Train(ae.inData)
	err := ae.inForest.Test(ae.inData)
	if err != nil {
		return err
	}
	ae.inProfiler.Fit(ae.stamps, ae.inData)

	/*t1 := common.StampToTime(ae.stamps[0])
	t2 := common.StampToTime(ae.stamps[len(ae.stamps)-1])
	ae.logger.Debug("%s: In Profile buckets filled %d / %d (%s / %s)", ae.Name(), ae.inProfiler.FilledCount(), len(ae.inProfiler.Buckets), t1, t2)*/

	ae.satForest.Train(ae.satData)
	err = ae.satForest.Test(ae.satData)
	if err != nil {
		return err
	}
	ae.satProfiler.Fit(ae.stamps, ae.satData)

	ae.outForest.Train(ae.outData)
	err = ae.outForest.Test(ae.outData)
	if err != nil {
		return err
	}
	ae.outProfiler.Fit(ae.stamps, ae.outData)

	return nil
}

type ApplicationEngineFileLoadKind = int

const (
	ApplicationEngineFileLoadKindData = iota
	ApplicationEngineFileLoadKindForest
)

var AllApplicationEngineFileLoadKinds = []ApplicationEngineFileLoadKind{ApplicationEngineFileLoadKindData, ApplicationEngineFileLoadKindForest}

func (ae *ApplicationEngine) decodeV001(names *common.Names, decoder *gob.Decoder, kinds []ApplicationEngineFileLoadKind) error {

	engineFile := ApplicationEngineFileV001{}
	err := decoder.Decode(&engineFile)
	if err != nil {
		return err
	}

	ae.ident = engineFile.Ident
	ae.hosts = names.FindByNames(engineFile.Hosts)
	ae.stamps = engineFile.Stamps
	ae.minutes = engineFile.Minutes

	if slices.Contains(kinds, ApplicationEngineFileLoadKindData) {

		lstamps := len(engineFile.Stamps)
		if lstamps != len(engineFile.Incoming.Data) ||
			lstamps != len(engineFile.Saturation.Data) ||
			lstamps != len(engineFile.Outgoing.Data) {
			return nil
		}
		ae.inData = engineFile.Incoming.Data
		ae.satData = engineFile.Saturation.Data
		ae.outData = engineFile.Outgoing.Data
	}

	if slices.Contains(kinds, ApplicationEngineFileLoadKindForest) {
		ae.inForest = engineFile.Incoming.Forest
		ae.satForest = engineFile.Saturation.Forest
		ae.outForest = engineFile.Outgoing.Forest
	}

	ae.inReqSlots = engineFile.Incoming.ReqSlots
	ae.inThruSlots = engineFile.Incoming.ThruSlots
	ae.inProfiler = engineFile.Incoming.Profile

	ae.satProfiler = engineFile.Saturation.Profile

	ae.outReqSlots = engineFile.Outgoing.ReqSlots
	ae.outThruSlots = engineFile.Outgoing.ThruSlots
	ae.outProfiler = engineFile.Outgoing.Profile

	return nil
}

func (ae *ApplicationEngine) load(names *common.Names, kinds []ApplicationEngineFileLoadKind) error {

	fpath := filepath.Join(ae.options.Path, fmt.Sprintf("%s.data", ae.ident))
	if !utils.FileExists(fpath) {
		return nil
	}

	f, err := os.Open(fpath)
	if err != nil {
		return err
	}
	defer f.Close()

	br := bufio.NewReader(f)

	decoder := gob.NewDecoder(br)

	var version string
	if err := decoder.Decode(&version); err != nil {
		return err
	}

	switch version {
	case ApplicationEngineV001:
		err = ae.decodeV001(names, decoder, kinds)
	}
	return err
}

func (ae *ApplicationEngine) LoadData(names *common.Names) error {
	return ae.load(names, []ApplicationEngineFileLoadKind{ApplicationEngineFileLoadKindData})
}

func (ae *ApplicationEngine) LoadForest(names *common.Names) error {
	return ae.load(names, []ApplicationEngineFileLoadKind{ApplicationEngineFileLoadKindForest})
}

func (ae *ApplicationEngine) Save(names *common.Names) error {

	fpath := filepath.Join(ae.options.Path, fmt.Sprintf("%s.data", ae.ident))

	dpath := filepath.Dir(fpath)
	if !utils.DirExists(dpath) {
		os.MkdirAll(dpath, os.ModePerm)
	}

	f, err := os.Create(fpath)
	if err != nil {
		return err
	}
	defer f.Close()

	bw := bufio.NewWriter(f)
	defer bw.Flush()

	encoder := gob.NewEncoder(bw)

	if err := encoder.Encode(ApplicationEngineV001); err != nil {
		return err
	}

	engineFile := ApplicationEngineFileV001{
		Ident:   ae.ident,
		Hosts:   names.FindByHashes(ae.hosts),
		Stamps:  ae.stamps,
		Minutes: ae.minutes,
		Incoming: ApplicationEngineFileIncoming{
			ReqSlots:  ae.inReqSlots,
			ThruSlots: ae.inThruSlots,
			Forest:    ae.inForest,
			Profile:   ae.inProfiler,
			Data:      ae.inData,
		},
		Saturation: ApplicationEngineFileSaturation{
			Forest:  ae.satForest,
			Profile: ae.satProfiler,
			Data:    ae.satData,
		},
		Outgoing: ApplicationEngineFileOutgoing{
			ReqSlots:  ae.outReqSlots,
			ThruSlots: ae.outThruSlots,
			Forest:    ae.outForest,
			Profile:   ae.outProfiler,
			Data:      ae.outData,
		},
	}
	return encoder.Encode(&engineFile)
}

func (ae *ApplicationEngine) extractPoints(vectors ApplicationEngineVectors) ApplicationFramePoints {

	points := ApplicationFramePoints{}
	//b := vectors.bucket
	//ms := vectors.minutes
	t := vectors.time

	if len(vectors.inVec) > vectors.inReqIdx && vectors.inValid[vectors.inReqIdx] {
		val := vectors.inVec[vectors.inReqIdx]
		max, min, med := ae.inProfiler.getLimitsWithShifts(t, vectors.inReqIdx, val, false, ae.shiftWeights)
		points.inRequests = NewApplicationFramePoint(vectors.time, val, min, max, med)
	}

	if len(vectors.inVec) > vectors.inThruIdx && vectors.inValid[vectors.inThruIdx] {
		val := vectors.inVec[vectors.inThruIdx]
		max, min, med := ae.inProfiler.getLimitsWithShifts(t, vectors.inThruIdx, val, false, ae.shiftWeights)
		points.inThroughput = NewApplicationFramePoint(vectors.time, val, min, max, med)
	}

	if len(vectors.inVec) > vectors.inLatIdx && vectors.inValid[vectors.inLatIdx] {
		val := vectors.inVec[vectors.inLatIdx]
		max, min, med := ae.inProfiler.getLimitsWithShifts(t, vectors.inLatIdx, val, false, ae.shiftWeights)
		points.inLatency = NewApplicationFramePoint(vectors.time, val, min, max, med)
	}

	if len(vectors.inVec) > vectors.inErrIdx && vectors.inValid[vectors.inErrIdx] {
		val := vectors.inVec[vectors.inErrIdx]
		max, min, med := ae.inProfiler.getLimitsWithShifts(t, vectors.inErrIdx, val, false, ae.shiftWeights)
		points.inErrors = NewApplicationFramePoint(vectors.time, val, min, max, med)
	}

	if len(vectors.outVec) > vectors.outReqIdx && vectors.outValid[vectors.outReqIdx] {
		val := vectors.outVec[vectors.outReqIdx]
		max, min, med := ae.outProfiler.getLimitsWithShifts(t, vectors.outReqIdx, val, false, ae.shiftWeights)
		points.outRequests = NewApplicationFramePoint(vectors.time, val, min, max, med)
	}

	if len(vectors.outVec) > vectors.outThruIdx && vectors.outValid[vectors.outThruIdx] {
		val := vectors.outVec[vectors.outThruIdx]
		max, min, med := ae.outProfiler.getLimitsWithShifts(t, vectors.outThruIdx, val, false, ae.shiftWeights)
		points.outThroughput = NewApplicationFramePoint(vectors.time, val, min, max, med)
	}

	if len(vectors.outVec) > vectors.outLatIdx && vectors.outValid[vectors.outLatIdx] {
		val := vectors.outVec[vectors.outLatIdx]
		max, min, med := ae.outProfiler.getLimitsWithShifts(t, vectors.outLatIdx, val, false, ae.shiftWeights)
		points.outLatency = NewApplicationFramePoint(vectors.time, val, min, max, med)
	}

	if len(vectors.outVec) > vectors.outErrIdx && vectors.outValid[vectors.outErrIdx] {
		val := vectors.outVec[vectors.outErrIdx]
		max, min, med := ae.outProfiler.getLimitsWithShifts(t, vectors.outErrIdx, val, false, ae.shiftWeights)
		points.outErrors = NewApplicationFramePoint(vectors.time, val, min, max, med)
	}

	if len(vectors.satVec) > vectors.appCPUIdx && vectors.satValid[vectors.appCPUIdx] {
		val := vectors.satVec[vectors.appCPUIdx]
		max, min, med := ae.satProfiler.getLimitsWithShifts(t, vectors.appCPUIdx, val, true, ae.shiftWeights)
		points.appCPU = NewApplicationFramePoint(vectors.time, val, min, max, med)
	}

	if len(vectors.satVec) > vectors.appMemIdx && vectors.satValid[vectors.appMemIdx] {
		val := vectors.satVec[vectors.appMemIdx]
		max, min, med := ae.satProfiler.getLimitsWithShifts(t, vectors.appMemIdx, val, true, ae.shiftWeights)
		points.appMem = NewApplicationFramePoint(vectors.time, val, min, max, med)
	}

	return points
}

func (ae *ApplicationEngine) predict(frame *ApplicationFrame) (*ApplicationFramePoints, *ApplicationCasePattern) {

	t := common.StampToTime(frame.stamp)

	vectors := ae.extractVectors(t, frame)
	points := ae.extractPoints(vectors)
	if points.IsEmpty() {
		return nil, nil
	}

	inLabels, _, _ := ae.inForest.Predict([][]float64{vectors.inVec})
	satLabels, _, _ := ae.satForest.Predict([][]float64{vectors.satVec})
	outLabels, _, _ := ae.outForest.Predict([][]float64{vectors.outVec})

	// no labels
	if len(inLabels) == 0 || len(satLabels) == 0 || len(outLabels) == 0 {
		return &points, nil
	}

	inAnom := inLabels[0] == 1
	satAnom := satLabels[0] == 1
	outAnom := outLabels[0] == 1

	classify := func(profiler *ApplicationProfiler, idx int, vec []float64, valid []bool, anom, satur bool) common.CaseLevel {
		return profiler.Classify(vectors.time, idx, vec[idx], anom, valid[idx], satur, ae.shiftWeights)
	}

	inReqLevel := classify(ae.inProfiler, vectors.inReqIdx, vectors.inVec, vectors.inValid, inAnom, false)
	inThruLevel := classify(ae.inProfiler, vectors.inThruIdx, vectors.inVec, vectors.inValid, inAnom, false)
	inLatLevel := classify(ae.inProfiler, vectors.inLatIdx, vectors.inVec, vectors.inValid, inAnom, false)
	inErrLevel := classify(ae.inProfiler, vectors.inErrIdx, vectors.inVec, vectors.inValid, inAnom, false)

	appCPULevel := classify(ae.satProfiler, vectors.appCPUIdx, vectors.satVec, vectors.satValid, satAnom, true)
	appMemLevel := classify(ae.satProfiler, vectors.appMemIdx, vectors.satVec, vectors.satValid, satAnom, true)

	outReqLevel := classify(ae.outProfiler, vectors.outReqIdx, vectors.outVec, vectors.outValid, outAnom, false)
	outThruLevel := classify(ae.outProfiler, vectors.outThruIdx, vectors.outVec, vectors.outValid, outAnom, false)
	outLatLevel := classify(ae.outProfiler, vectors.outLatIdx, vectors.outVec, vectors.outValid, outAnom, false)
	outErrLevel := classify(ae.outProfiler, vectors.outErrIdx, vectors.outVec, vectors.outValid, outAnom, false)

	pattern := &ApplicationCasePattern{
		inRequests:    inReqLevel,
		inThroughput:  inThruLevel,
		inLatency:     inLatLevel,
		inErrors:      inErrLevel,
		appCPU:        appCPULevel,
		appMem:        appMemLevel,
		outRequests:   outReqLevel,
		outThroughput: outThruLevel,
		outLatency:    outLatLevel,
		outErrors:     outErrLevel,
	}
	return &points, pattern
}

func (ae *ApplicationEngine) aggregateFrames(frames []*ApplicationFrame) ApplicationFrame {

	sumTraffic := func(values, sum ApplicationTrafficValues, count map[common.TrafficKind]int) {

		for k, v := range values {
			vr := sum[k]
			if v != nil {
				vn := *v
				if vr != nil {
					vn = vn + *vr
				}
				sum[k] = &vn
				vc, ok := count[k]
				if !ok {
					count[k] = 1
				} else {
					count[k] = vc + 1
				}
			}
		}
	}

	avgTraffic := func(sum ApplicationTrafficValues, count map[common.TrafficKind]int) ApplicationTrafficValues {

		r := make(ApplicationTrafficValues)
		for k, v := range sum {

			c, ok := count[k]
			if v == nil || !ok {
				continue
			}
			v1 := common.Traffic(float64(*v) / float64(c))
			r[k] = &v1
		}
		return r
	}

	sumLatency := func(value ApplicationLatencyValue, sum ApplicationLatencyValue, cnt int) (ApplicationLatencyValue, int) {

		if value != nil {
			vn := *value
			if sum != nil {
				vn = *sum + vn
			}
			return &vn, cnt + 1
		}
		return sum, cnt
	}

	avgLatency := func(sum ApplicationLatencyValue, cnt int) ApplicationLatencyValue {

		if sum != nil && cnt > 0 {
			v := common.Latency(float64(*sum) / float64(cnt))
			return &v
		}
		return sum
	}

	sumErrors := func(value ApplicationErrorsValue, sum ApplicationErrorsValue, cnt int) (ApplicationErrorsValue, int) {

		if value != nil {
			vn := *value
			if sum != nil {
				vn = *sum + vn
			}
			return &vn, cnt + 1
		}
		return sum, cnt
	}

	avgErrors := func(sum ApplicationErrorsValue, cnt int) ApplicationErrorsValue {

		if sum != nil && cnt > 0 {
			v := common.Errors(float64(*sum) / float64(cnt))
			return &v
		}
		return sum
	}

	sumAppSaturation := func(value ApplicationSaturationValue, sum ApplicationSaturationValue, cnt int) (ApplicationSaturationValue, int) {

		if value != nil {
			vn := *value
			if sum != nil {
				vn = *sum + vn
			}
			return &vn, cnt + 1
		}
		return sum, cnt
	}

	avgAppSaturation := func(sum ApplicationSaturationValue, cnt int) ApplicationSaturationValue {

		if sum != nil && cnt > 0 {
			v := common.Saturation(float64(*sum) / float64(cnt))
			return &v
		}
		return sum
	}

	sumInRequests := make(ApplicationTrafficValues)
	cntInRequests := make(map[common.TrafficKind]int)
	sumInThroughput := make(ApplicationTrafficValues)
	cntInThroughput := make(map[common.TrafficKind]int)
	var sumInLatency ApplicationLatencyValue
	var cntInLatency int
	var sumInErrors ApplicationErrorsValue
	var cntInErrors int

	var sumAppCPU ApplicationSaturationValue
	var cntAppCPU int
	var sumAppMem ApplicationSaturationValue
	var cntAppMem int

	sumOutRequests := make(ApplicationTrafficValues)
	cntOutRequests := make(map[common.TrafficKind]int)
	sumOutThroughput := make(ApplicationTrafficValues)
	cntOutThroughput := make(map[common.TrafficKind]int)
	var sumOutLatency ApplicationLatencyValue
	var cntOutLatency int
	var sumOutErrors ApplicationErrorsValue
	var cntOutErrors int

	for _, f := range frames {

		sumTraffic(f.inRequests, sumInRequests, cntInRequests)
		sumTraffic(f.inThroughput, sumInThroughput, cntInThroughput)
		sumInLatency, cntInLatency = sumLatency(f.inLatency, sumInLatency, cntInLatency)
		sumInErrors, cntInErrors = sumErrors(f.inErrors, sumInErrors, cntInErrors)

		sumAppCPU, cntAppCPU = sumAppSaturation(f.appCPU, sumAppCPU, cntAppCPU)
		sumAppMem, cntAppMem = sumAppSaturation(f.appMem, sumAppMem, cntAppMem)

		sumTraffic(f.outRequests, sumOutRequests, cntOutRequests)
		sumTraffic(f.outThroughput, sumOutThroughput, cntOutThroughput)
		sumOutLatency, cntOutLatency = sumLatency(f.outLatency, sumOutLatency, cntOutLatency)
		sumOutErrors, cntOutErrors = sumErrors(f.outErrors, sumOutErrors, cntOutErrors)
	}

	return ApplicationFrame{

		inRequests:   avgTraffic(sumInRequests, cntInRequests),
		inThroughput: avgTraffic(sumInThroughput, cntInThroughput),
		inLatency:    avgLatency(sumInLatency, cntInLatency),
		inErrors:     avgErrors(sumInErrors, cntInErrors),

		appCPU: avgAppSaturation(sumAppCPU, cntAppCPU),
		appMem: avgAppSaturation(sumAppMem, cntAppMem),

		outRequests:   avgTraffic(sumOutRequests, cntOutRequests),
		outThroughput: avgTraffic(sumOutThroughput, cntOutThroughput),
		outLatency:    avgLatency(sumOutLatency, cntOutLatency),
		outErrors:     avgErrors(sumOutErrors, cntOutErrors),
	}
}

func (ae *ApplicationEngine) Ready() bool {

	if !ae.inForest.Trained || !ae.inForest.Tested ||
		!ae.satForest.Trained || !ae.satForest.Tested ||
		!ae.outForest.Trained || !ae.outForest.Tested {
		return false
	}
	return true
}

func (ae *ApplicationEngine) Exists(stamp common.Stamp) bool {

	if len(ae.minutes) == 0 {
		return false
	}

	t := common.StampToTime(stamp)

	// If no shifts are configured, fall back to checking the exact timestamp
	if len(ae.shiftWeights) == 0 {
		key := ae.weeklyMinuteKey(t)
		return slices.Contains(ae.minutes, key)
	}

	// Check if at least one shifted time bucket exists in recorded minutes
	for _, sw := range ae.shiftWeights {
		shiftedTime := t.Add(-sw.Shift)
		key := ae.weeklyMinuteKey(shiftedTime)
		if slices.Contains(ae.minutes, key) {
			return true
		}
	}

	return false
}

func (ae *ApplicationEngine) Consolidate(frames []*ApplicationFrame) *ApplicationFrame {

	if len(frames) == 0 {
		return nil
	}

	// sort frames by time stamp
	slices.SortFunc(frames, func(a *ApplicationFrame, b *ApplicationFrame) int {
		return cmp.Compare(a.Stamp(), b.Stamp())
	})

	first := frames[0]
	last := frames[len(frames)-1]

	begin := first.Stamp()
	end := last.Stamp()

	frame := ae.aggregateFrames(frames)

	frame.name = first.name
	frame.hash = first.hash
	frame.kind = first.kind
	frame.dimension = first.dimension

	// consolidate hosts
	hosts := []common.Hash{}
	for _, f := range frames {
		hosts = append(hosts, f.hosts...)
	}
	frame.hosts = common.Unique(hosts)

	// consolidate outgoings
	outgoings := []common.Hash{}
	for _, f := range frames {
		outgoings = append(outgoings, f.outgoings...)
	}
	frame.outgoings = common.Unique(outgoings)

	frame.stamp = begin
	frame.begin = begin
	frame.end = end

	return &frame
}

func (ae *ApplicationEngine) Diagnose(frame *ApplicationFrame, cases *ApplicationCases) (*ApplicationFramePoints, *ApplicationCaseVerdict) {

	if frame == nil {
		return nil, nil
	}

	points, pattern := ae.predict(frame)
	cs, score := cases.Match(pattern)
	if cs == nil {
		return points, nil
	}

	verdict := &ApplicationCaseVerdict{
		acase: cs,
		score: score,
	}
	return points, verdict
}

func NewApplicationEngine(ident string, hash common.Hash, options *ApplicationEngineOptions, observability *common.Observability) *ApplicationEngine {

	profileKind := common.StringToProfileKind(options.ProfileKind)

	shiftWeights := common.ParseShiftWeights(options.ShiftWeights)
	if len(shiftWeights) == 0 {
		shiftWeights = append(shiftWeights, common.ForestShiftWeight{
			Shift:  7 * 24 * time.Hour,
			Weight: 1.0,
		})
	}

	return &ApplicationEngine{

		logger: observability.Logs(),

		ident:   ident,
		hash:    hash,
		options: options,

		inReqSlots:  NewApplicationTrafficSlots(options.InRequestsMaxSlots),
		inThruSlots: NewApplicationTrafficSlots(options.InThroughputMaxSlots),

		outReqSlots:  NewApplicationTrafficSlots(options.OutRequestsMaxSlots),
		outThruSlots: NewApplicationTrafficSlots(options.OutThroughputMaxSlots),

		inForest:  iforest.NewForest(options.TreesNumber, options.SubsampleSize, options.OutlierRatio),
		satForest: iforest.NewForest(options.TreesNumber, options.SubsampleSize, options.OutlierRatio),
		outForest: iforest.NewForest(options.TreesNumber, options.SubsampleSize, options.OutlierRatio),

		inProfiler:  NewApplicationProfiler(options.RangeMultiplier, profileKind),
		satProfiler: NewApplicationProfiler(options.RangeMultiplier, profileKind),
		outProfiler: NewApplicationProfiler(options.RangeMultiplier, profileKind),

		shiftWeights: shiftWeights,
	}
}
