package geministable2

import (
	"math"

	"github.com/hivehelsinki/hive-arena/arena"
)

const pvpInf = 1000000

type pvpTask uint8

const (
	ptIdle pvpTask = iota
	ptHome
	ptHarvest
	ptHold
	ptBuild
	ptRob
	ptBreak
	ptSeal
)

type pvpAct uint8

const (
	paStay pvpAct = iota
	paMove
	paForage
	paDeliver
	paAttack
	paHive
	paWall
)

type pvpSeg uint8

const (
	psEarly pvpSeg = iota
	psMid
	psLate
)

type pvpConfig struct {
	// Fields & regrowth valuation
	Keep        int
	Deny        float64
	OmegaRoot   float64
	OmegaTrip   float64
	OmegaRange  float64
	ShareRange  float64
	KillMargin  float64
	EnemyBank   float64
	GrowMin     float64
	GrowStart   int
	GrowEnd     int
	Churn0      float64
	Churn1      float64
	HarvestDeny float64

	// Pressure & combat risk
	HeatRange  int
	HeatDecay  float64
	BaseHeat   float64
	BaseRange  float64
	PreyDecay  float64
	HazPrior   float64
	HazWeight  float64
	HazLow     int
	EsHaz      float64
	RobPrior   float64
	RobWeight  float64
	RobCost    float64
	Vuln2      float64
	Vuln3      float64
	Danger     float64
	DangerPath bool

	// Holding & robbing
	DenyHorizon float64
	DenyW       float64
	GrabPrior   float64
	GrabWeight  float64
	HoldHorizon float64
	GuardHaz    float64
	GuardWeight float64
	GuardFall   float64
	GuardRange  int
	GuardGrow   float64
	RootBias    float64
	Stick       float64
	Rob         float64
	StealP      float64
	RobPosts    int
	RobSpread   float64
	RootPrey    float64

	// Macro expansion & spawning
	BeeTurn      float64
	StreamW      float64
	HiveMin      float64
	HiveLate     float64
	PayMax       float64
	HiveNear     float64
	SiteEs       float64
	WorkEs       float64
	BuildWait    int
	SiteKeep     float64
	SiteOnField  bool
	MaxHives     int
	SpawnHorizon float64
	SpawnMargin  float64
	PostLife     float64
	PostStable   float64
	SpawnPref    float64
	MaxBees      int
	SpawnUntil   int

	// Order priorities, relays, breaches, seals
	HandInPri      float64
	StealHive      float64
	GuardPri       float64
	HomePri        float64
	StealPri       float64
	EarlyMovePri   float64
	IdleEarlyPri   float64
	LateAmbushPri  float64
	LateForagePri  float64
	TripClaim      int
	Relay          float64
	RelayWeight    float64
	RelayWalk      bool
	RelayHome      int
	IdlePrior      float64
	IdleWeight     float64
	WallSteps      int
	BreakW         float64
	AccessW        float64
	BreakMax       int
	SealW          float64
	SealMax        int
	SealRisk       float64
	SealWeight     float64
	WallsW         float64
	WallHeat       float64
	WallDecay      float64
	PillarTurns    int
	MoveSlack      int
	OrderDomMargin int
	// UnitsPerPlayer (3+ players): estEnemyUnits is the largest single
	// opponent's units, not all opponents' together (orders run in rounds:
	// round k is every player's k-th order, so outlasting the longest list is
	// what counts)
	UnitsPerPlayer bool
	// MPLate250, MPLate400 (3+ players): the least spawn margin from turn 250
	// and from turn 400
	MPLate250 float64
	MPLate400 float64
	// ContestPen (4+ players): a hive site nearer an enemy home than ours has
	// its net value times this
	ContestPen float64
	// MPBeesPerHive (3+ players; 0: off): while we have fewer bees than
	// this times our hives, saving for the next hive does not stop spawning
	MPBeesPerHive float64
	// MPSiteWalk (3+ players; 0: off): a hive site's net value minus this per
	// step from our hives beyond MPSiteWalkFree
	MPSiteWalk     float64
	MPSiteWalkFree int
	// MPFundedKeep (3+ players; 0: off): with the hive paid for, the
	// committed site is kept while its net value is at least this
	MPFundedKeep float64
	// MPHoardMin (3+ players; 0: off): with a hive and two bees in the bank,
	// a site qualifies at this net value (below HiveMin / HiveLate)
	MPHoardMin float64
	// MPSiteStall (3+ players; 0: off): a site whose builder has come no
	// nearer in this many turns is banned for MPSiteBan turns
	MPSiteStall int
	MPSiteBan   int
	// MPRichFrom (3+ players; 0: off): a map with at least this many fields
	// a player is rich
	MPRichFrom float64
	// MPRichHiveMin (rich maps; 0: off): hive sites qualify from this net value
	MPRichHiveMin float64
	// MPSafeFrom (3+ players; 0: 0.357, mapclass's 6p edge): the map is safe
	// when the fields 4+ steps nearer our hive than any other are at least
	// this share of a fair part (mapclass's safeShare), else contested (read
	// by GEM_MP's c: and s: settings)
	MPSafeFrom float64

	// Opening planner & alternatives
	OpenRank   int
	OpenWorth  bool
	OpenApart  int
	OpenBees   int
	OpenFix    bool
	PlanOpen   int
	PlanCombos bool
	PlanPer    int
	PlanBy     int
}

func defaultPvPConfig() pvpConfig {
	return pvpConfig{
		Keep:        1,
		Deny:        0.7253,
		OmegaRoot:   1.019,
		OmegaTrip:   0.4816,
		OmegaRange:  8.181,
		ShareRange:  5.798,
		KillMargin:  1.974,
		EnemyBank:   0.6784,
		GrowMin:     0.2663,
		GrowStart:   50,
		GrowEnd:     200,
		Churn0:      0.01023,
		Churn1:      0.07654,
		HarvestDeny: 0.2977,

		HeatRange:  6,
		HeatDecay:  0.696,
		BaseHeat:   0.5112,
		BaseRange:  7.002,
		PreyDecay:  0.7154,
		HazPrior:   0.008,
		HazWeight:  2638,
		HazLow:     2,
		EsHaz:      9.5,
		RobPrior:   0.09551,
		RobWeight:  3.197,
		RobCost:    0.6832,
		Vuln2:      0.335,
		Vuln3:      0.1014,
		Danger:     1.47,
		DangerPath: true,

		DenyHorizon: 150.6,
		DenyW:       0.9718,
		GrabPrior:   0.0009093,
		GrabWeight:  2623,
		HoldHorizon: 26.82,
		GuardHaz:    0.3071,
		GuardWeight: 28.39,
		GuardFall:   0.4096,
		GuardRange:  2,
		GuardGrow:   2.717,
		RootBias:    0.05,
		Stick:       0.1542,
		Rob:         1.65,
		StealP:      0.1557,
		RobPosts:    40,
		RobSpread:   0.4277,
		RootPrey:    2.422,

		BeeTurn:      0.07264,
		StreamW:      0.7873,
		HiveMin:      3.0,
		HiveLate:     3.5,
		PayMax:       180.0,
		HiveNear:     0.332,
		SiteEs:       0.5243,
		WorkEs:       0.9721,
		BuildWait:    3,
		SiteKeep:     -3.566,
		SiteOnField:  true,
		MaxHives:     12,
		SpawnHorizon: 151.4,
		SpawnMargin:  1.20,
		PostLife:     220,
		PostStable:   0.9577,
		SpawnPref:    1.20,
		MaxBees:      60,
		SpawnUntil:   240,

		HandInPri:      16.0,
		StealHive:      17.0,
		GuardPri:       12.0,
		HomePri:        11.0,
		StealPri:       14.0,
		EarlyMovePri:   4.0,
		IdleEarlyPri:   2.0,
		LateAmbushPri:  12.0,
		LateForagePri:  5.0,
		TripClaim:      2,
		Relay:          0.9555,
		RelayWeight:    19.7,
		RelayWalk:      true,
		RelayHome:      2,
		IdlePrior:      0.2668,
		IdleWeight:     10.68,
		WallSteps:      7,
		BreakW:         1.071,
		AccessW:        8.24,
		BreakMax:       12,
		SealW:          0,
		SealMax:        3,
		SealRisk:       0.00055,
		SealWeight:     20000,
		WallsW:         0,
		WallHeat:       0.30,
		WallDecay:      0.85,
		PillarTurns:    6,
		MoveSlack:      2,
		OrderDomMargin: 1,

		OpenApart:  3,
		OpenBees:   -1,
		OpenFix:    true,
		PlanOpen:   100,
		PlanCombos: true,
		PlanPer:    3,
		PlanBy:     12,
	}
}

type pField struct {
	hex         int
	stock       int
	prev        int
	seen        int
	lastSeen    int
	seenNow     bool
	alive       bool
	root        bool
	eroot       bool
	cared       bool
	grabCared   bool
	gExp        bool
	occ         int // 0=empty/friendly-free, 1=ours, 2=enemy
	enemyOn     int
	enemyFor    int
	took        int
	dh          int
	de          int
	keep        int
	claims      int
	queued      int
	holder      int
	sealIn      bool
	heat        float64
	wUs         float64
	wThem       float64
	hz          float64
	near        float64
	es          float64
	pSafe       float64
	protect     float64
	deny        float64
	holdVal     float64
	stake       float64
	learned     float64
	learnedHold float64
	dCache      []int
	dVer        int
}

type pBee struct {
	at         int
	id         int
	flower     bool
	memTask    pvpTask
	memHex     int
	memRate    float64
	memLastAt  int
	memTrip    int
	memWork    float64
	memStuck   int
	memWaited  int
	task       pvpTask
	act        pvpAct
	seg        pvpSeg
	dir        arena.Direction
	fi         int
	thex       int
	goal       int
	moveTo     int
	pri        float64
	rate       float64
	done       bool
	static     bool
	allowWalls bool
	moved      bool
	wanted     bool
	waits      bool
	idleLate   bool
	foraged    bool
	delivered  bool
	state      uint8
	dep        int
	depth      int
	fw         [6]int
	nfw        int8
	note       string
}

type pPost struct {
	hex    int
	val    float64
	stable float64
	dist   []int
	taken  bool
}

type pBreak struct {
	hex   int
	val   float64
	dist  []int
	taken bool
}

type pSeal struct {
	hex   int
	val   float64
	stake float64
	dist  []int
	taken bool
}

type prevBeeSnap struct {
	hex       int
	to        int
	flower    bool
	task      pvpTask
	thex      int
	rate      float64
	trip      int
	work      float64
	forageFi  int
	idleLate  bool
	delivered bool
	adjE      int
	stuck     int
	waited    int
	wanted    bool
}

type pendingRelay struct {
	relayer int
	donor   int
}

type pvpEngine struct {
	cfg     pvpConfig
	n       int
	players int
	turn    int
	maxTurn int
	bank    int
	income  float64

	lastTurn  int
	lastBank  int
	lastSpend int

	fields     []pField
	fieldID    []int
	bees       []pBee
	beeAt      []int
	prevBees   []prevBeeSnap
	prevRelays []pendingRelay

	hives         []int
	enemyHives    []int
	enemyBees     []int
	estEnemyUnits int
	walls         []int
	adjE          []int
	heat          []float64
	prey          []float64
	enemyVisit    []float64
	stay          []int
	pillar        []bool

	home      []int
	ehome     []int
	raid      []int
	danger    []int
	dangerRel []int
	wallDist  []int

	relStand []int // hex -> stationary d=1 relayer bee idx or -1
	relBook  []bool

	posts  []pPost
	breaks []pBreak
	seals  []pSeal
	cover  []int

	site    int
	siteNet float64
	// MPSiteStall: the builder's best steps to the site, when, and banned sites
	stallSite int
	stallBest int
	stallT    int
	siteBan   map[int]int
	crowd     int // 0: not known yet, 1: safe, 2: contested (MPSafeFrom)
	sitePay   float64
	siteNear  int
	siteDist  []int
	siteTaken bool
	siteVer   int
	siteETA   int
	pendHive  int
	hiveAfter bool

	structVer int
	lastHives int
	lastWalls int

	// Opening planner & forced-opening state
	startTurn  int
	startHives int
	openSite   int
	openSiteT  int
	openMade   int
	openNoBee  int
	openBuilt  bool
	openLost   bool
	lastSpawns int
	planned    bool
	isRollout  bool
	planSt     *pvpPlanState

	// Bayesian online counters
	taken     float64
	expo      float64
	expoLow   float64
	grabbed   float64
	robbed    float64
	carryExpo float64
	gEnter    float64
	gExpo     float64
	relGot    float64
	relTries  float64
	idleGot   float64
	idleTries float64
	sealHit   float64
	sealExpo  float64

	spawns []arena.Order
	bfsQ   []int
	tmpD   []int
	avoid  []bool

	sealReach []int
	sealSrc   []bool
	sealSnk   []bool
	sealCap   []bool
	sealFint  []int16
	sealFlow  [][6]int16
	sealVis   []bool
	sealPrev  []int
	sealTag   []int8
	sealQ     []int
	sealHexes []int
	sealLast  []int
	sealLastT int
	sealLastV float64
	sealHeld  bool
}

func newPvPEngine(w *World) *pvpEngine {
	n := w.n
	cfg := defaultPvPConfig()
	if w.numPlayers >= 3 {
		// Replace 1v1-tuned weights with multiplayer-calibrated defaults for 3P-6P FFA.
		cfg.Deny = 1.0
		cfg.OmegaRoot = 0.9
		cfg.OmegaTrip = 0.5
		cfg.OmegaRange = 8.0
		cfg.ShareRange = 5.0
		cfg.KillMargin = 2.0
		cfg.EnemyBank = 0.8
		cfg.GrowMin = 0.3
		cfg.Churn0 = 0.01
		cfg.Churn1 = 0.08
		cfg.HarvestDeny = 0.3
		cfg.HeatDecay = 0.97
		cfg.BaseHeat = 0.5
		cfg.BaseRange = 6.0
		cfg.PreyDecay = 0.98
		cfg.HazPrior = 0.003
		cfg.HazWeight = 3000
		cfg.EsHaz = 10.0
		cfg.RobPrior = 0.1
		cfg.RobWeight = 3.0
		cfg.RobCost = 0.7
		cfg.Vuln2 = 0.35
		cfg.Vuln3 = 0.1
		cfg.Danger = 1.5
		cfg.DenyHorizon = 150.0
		cfg.DenyW = 1.0
		cfg.GrabPrior = 0.001
		cfg.GrabWeight = 3000
		cfg.HoldHorizon = 30.0
		cfg.GuardHaz = 0.35
		cfg.GuardWeight = 30.0
		cfg.GuardFall = 0.4
		cfg.GuardGrow = 2.0
		cfg.RootBias = 0.02
		cfg.Stick = 0.15
		cfg.StealP = 0.25
		cfg.RobPosts = 20
		cfg.RobSpread = 0.5
		cfg.RootPrey = 1.0
		cfg.BeeTurn = 0.06
		cfg.StreamW = 1.0
		cfg.HiveMin = 4.0
		cfg.HiveLate = 4.0
		cfg.PayMax = 150.0
		cfg.HiveNear = 0.3
		cfg.SiteEs = 0.6
		cfg.WorkEs = 1.0
		cfg.SiteKeep = -4.0
		cfg.SpawnHorizon = 100.0
		cfg.SpawnMargin = 1.30
		cfg.PostLife = 300
		cfg.PostStable = 1.0
		cfg.SpawnPref = 1.50
		cfg.SpawnUntil = 400
		cfg.Relay = 1.0
		cfg.RelayWeight = 20.0
		cfg.IdlePrior = 0.25
		cfg.IdleWeight = 10.0
		cfg.BreakW = 1.0
		cfg.AccessW = 8.0
		cfg.SealRisk = 0.0005
		cfg.SealWeight = 20000
		cfg.WallDecay = 0.95
		// The order-limit spawner sizes us against the opponents' units: in
		// a free-for-all it bought bees with no value check up to MaxBees
		// (2026-12-08: off, every count +20..+40 points against
		// nectar-stable11, and no low MaxBees needed to hold it back).
		cfg.OrderDomMargin = 0
		cfg.MaxBees = 60
		// By player count (tune each separately; 2-player games never come here)
		// Hive sites: HiveMin 2.0, HiveLate 2.5, PayMax 260 at every count
		// (6 players: avg place 2.10 -> 1.85 against nectar-stable11's field;
		// 3 and 4 players: first 35 -> 42% and 37 -> 45% against
		// nectar-stable11, rl2 (and c100) over the interpolated 2.75 / 2.5;
		// the 1v1 value 3.0 and 1.5 no better). Rob 0.55 except at 4 players
		// (3 players: first 42 -> 50% over 0.85; 4 players 45 -> 42%).
		switch {
		case w.numPlayers == 4:
			cfg.Rob = 0.70
		default:
			cfg.Rob = 0.55
		}
		cfg.HiveMin, cfg.HiveLate, cfg.PayMax = 2.0, 2.5, 260
		if w.numPlayers >= 3 {
			// v60/v61, from v64 also 4 players (4p, 480 games: top 2
			// 76.2/68.3 -> 80.4/75.4%), from v65 also 3 (3p, 1080 games:
			// top 2 87.0/87.1 -> 89.3/90.0%)
			// 6 players, random pool of 10 stables, 240 games (seeds 71000..):
			// top 3 90.8 -> 94.2%, avg place 1.94 -> 1.84. Far sites go
			// stale while the builder walks, and new bees wait for hive money.
			cfg.MPBeesPerHive = 3
			cfg.MPSiteWalk, cfg.MPSiteWalkFree = 0.6, 6
			// v61: the builder chased sites rivals took first while the bank
			// grew to 40+; with the hive paid for keep the site, and with a
			// hive and two bees banked take a weaker one (360 games: top 3
			// 93.3 -> 94.7%, avg place 1.85 -> 1.79)
			cfg.MPFundedKeep, cfg.MPHoardMin = -15, -5
		}
		if w.numPlayers >= 5 {
			// v62 and v63 are 5+ players only (4p, 240 games: with v62 80.4 ->
			// 78.8%, with v63 -> 78.3%)
			// v62: a builder that came no nearer its site in 20 turns (rivals
			// in the way) leaves it for 200 turns (360 games: top 3 86.7/84.6
			// -> 90.0/85.4%; tough fields 63.3/75.0 -> 61.7/75.0%)
			cfg.MPSiteStall, cfg.MPSiteBan = 20, 200
			// v63: on rich maps (19+ fields a player) hive sites qualify from net
			// 1.0 (960 games: top 3 v62 84.0/85.4/90.0 -> 86.3/87.1/90.0%; tough
			// fields 61.7/75.0 -> 66.7/71.7%)
			cfg.MPRichFrom, cfg.MPRichHiveMin = 19, 1.0
		}
		cfg.UnitsPerPlayer = true
		cfg.MPLate250 = 1.75
		cfg.MPLate400 = 2.15
		cfg.ContestPen = 0.70
		applyMPOverrides(&cfg, w.numPlayers)
	}
	e := &pvpEngine{
		cfg:        cfg,
		n:          n,
		players:    max(2, w.numPlayers),
		lastTurn:   -1,
		startTurn:  int(w.turn),
		startHives: len(w.ourHives),
		openSite:   -1,
		openSiteT:  -1,
		fieldID:    make([]int, n),
		beeAt:      make([]int, n),
		adjE:       make([]int, n),
		heat:       make([]float64, n),
		prey:       make([]float64, n),
		enemyVisit: make([]float64, n),
		stay:       make([]int, n),
		pillar:     make([]bool, n),
		home:       make([]int, n),
		ehome:      make([]int, n),
		raid:       make([]int, n),
		danger:     make([]int, n),
		dangerRel:  make([]int, n),
		wallDist:   make([]int, n),
		relStand:   make([]int, n),
		cover:      make([]int, n),
		site:       -1,
		pendHive:   -1,
		siteDist:   make([]int, n),
		bfsQ:       make([]int, n),
		tmpD:       make([]int, n),
		avoid:      make([]bool, n),
	}
	for i := range e.fieldID {
		e.fieldID[i] = -1
		e.beeAt[i] = -1
		e.relStand[i] = -1
	}
	return e
}

func (e *pvpEngine) isPassable(w *World, h int) bool {
	if h < 0 || h >= e.n {
		return false
	}
	t := w.terrain[h]
	if t != arena.EMPTY && t != arena.FIELD {
		return false
	}
	if ent := w.entity[h]; ent != nil && (ent.Type == arena.HIVE || ent.Type == arena.WALL) {
		return false
	}
	return true
}

func (e *pvpEngine) isBlocked(w *World, h int) bool {
	if !e.isPassable(w, h) {
		return true
	}
	if ent := w.entity[h]; ent != nil && ent.Player != w.player {
		return true
	}
	return false
}

func (e *pvpEngine) hexDist(w *World, a, b int) int {
	if a == b {
		return 0
	}
	if a < 0 || b < 0 || a >= e.n || b >= e.n {
		return pvpInf
	}
	if d := w.distStatic(a, b); d >= 0 {
		return d
	}
	ca, cb := w.coords[a], w.coords[b]
	dr := ca.Row - cb.Row
	if dr < 0 {
		dr = -dr
	}
	dc := ca.Col - cb.Col
	if dc < 0 {
		dc = -dc
	}
	if dc <= dr {
		return dr
	}
	return dr + (dc-dr)/2
}

func (e *pvpEngine) bfs(w *World, dist []int, srcs []int, avoid []bool) {
	for i := range dist {
		dist[i] = pvpInf
	}
	head, tail := 0, 0
	for _, s := range srcs {
		if s >= 0 && s < e.n && dist[s] == pvpInf {
			dist[s] = 0
			e.bfsQ[tail] = s
			tail++
		}
	}
	for head < tail {
		u := e.bfsQ[head]
		head++
		du := dist[u] + 1
		for d := 0; d < 6; d++ {
			v := w.adj[u][d]
			if v < 0 || dist[v] != pvpInf || e.isBlocked(w, v) {
				continue
			}
			if avoid != nil && avoid[v] {
				continue
			}
			dist[v] = du
			e.bfsQ[tail] = v
			tail++
		}
	}
}

func (e *pvpEngine) bfsFromHexes(w *World, dist []int, srcs []int) {
	e.bfs(w, dist, srcs, nil)
}

func (e *pvpEngine) bfsPassable(w *World, dist []int, srcs []int, stopAtPillar bool) {
	for i := range dist {
		dist[i] = pvpInf
	}
	head, tail := 0, 0
	for _, s := range srcs {
		if s >= 0 && s < e.n && dist[s] == pvpInf {
			dist[s] = 0
			e.bfsQ[tail] = s
			tail++
		}
	}
	for head < tail {
		u := e.bfsQ[head]
		head++
		du := dist[u] + 1
		for d := 0; d < 6; d++ {
			v := w.adj[u][d]
			if v < 0 || dist[v] != pvpInf || !e.isPassable(w, v) {
				continue
			}
			dist[v] = du
			if !stopAtPillar || !e.pillar[v] {
				e.bfsQ[tail] = v
				tail++
			}
		}
	}
}

func (e *pvpEngine) bfsWeighted(w *World, dist []int, srcs []int, allowWalls bool, wallCost int, hazardPenalty int) {
	seeds := make([][2]int, 0, len(srcs))
	for _, s := range srcs {
		if s >= 0 && s < e.n {
			seeds = append(seeds, [2]int{s, 0})
		}
	}
	e.bfsWeightedSeeds(w, dist, seeds, allowWalls, wallCost, hazardPenalty)
}

func (e *pvpEngine) bfsWeightedSeeds(w *World, dist []int, seeds [][2]int, allowWalls bool, wallCost int, hazardPenalty int) {
	e.bfsWeightedBlocked(w, dist, seeds, allowWalls, wallCost, hazardPenalty, nil)
}

func (e *pvpEngine) bfsWeightedBlocked(w *World, dist []int, seeds [][2]int, allowWalls bool, wallCost int, hazardPenalty int, block []bool) {
	e.bfsWeightedBlockedDest(w, dist, seeds, allowWalls, wallCost, hazardPenalty, block, false)
}

func (e *pvpEngine) bfsWeightedBlockedDest(w *World, dist []int, seeds [][2]int, allowWalls bool, wallCost int, hazardPenalty int, block []bool, destCost bool) {
	for i := range dist {
		dist[i] = pvpInf
	}
	// Dial's algorithm bucket queue over bounded edge weights [4 .. 120].
	const maxBuckets = 512
	var buckets [maxBuckets][]int
	curDist := pvpInf
	push := func(v, d int) {
		if d < dist[v] {
			dist[v] = d
			buckets[d%maxBuckets] = append(buckets[d%maxBuckets], v)
			if d < curDist {
				curDist = d
			}
		}
	}
	for _, sd := range seeds {
		s, d := sd[0], sd[1]
		if s >= 0 && s < e.n && d >= 0 {
			push(s, d)
		}
	}
	if curDist >= pvpInf {
		return
	}
	processed := 0
	for d := curDist; processed < e.n && d-curDist < maxBuckets; d++ {
		b := d % maxBuckets
		if len(buckets[b]) == 0 {
			continue
		}
		curDist = d
		q := buckets[b]
		buckets[b] = nil
		for i := 0; i < len(q); i++ {
			u := q[i]
			if d != dist[u] {
				continue
			}
			processed++
			for dir := 0; dir < 6; dir++ {
				v := w.adj[u][dir]
				if v < 0 {
					continue
				}
				t := w.terrain[v]
				if t != arena.EMPTY && t != arena.FIELD {
					continue
				}
				step := 4
				if destCost {
					if ent := w.entity[v]; ent != nil {
						if ent.Type == arena.HIVE || ent.Type == arena.WALL {
							continue
						}
					}
					if allowWalls {
						if ent := w.entity[u]; ent != nil && ent.Type == arena.WALL && ent.Player != w.player {
							step += wallCost * 4
						}
					}
					if hazardPenalty > 0 && e.adjE[u] > 0 {
						step += e.adjE[u] * hazardPenalty
					}
				} else {
					if ent := w.entity[v]; ent != nil {
						if ent.Type == arena.HIVE {
							continue
						}
						if ent.Type == arena.WALL {
							if !allowWalls || ent.Player == w.player {
								continue
							}
							step += wallCost * 4
						} else if ent.Player != w.player {
							continue
						}
					}
					if hazardPenalty > 0 && e.adjE[v] > 0 {
						step += e.adjE[v] * hazardPenalty
					}
				}
				if step > 120 {
					step = 120
				}
				if uDist := d + step; uDist < dist[v] {
					if block != nil && (block[v] || e.pillar[v]) {
						dist[v] = uDist
						continue
					}
					push(v, uDist)
				}
			}
		}
	}
}

func (e *pvpEngine) fieldDist(w *World, fi int) []int {
	f := &e.fields[fi]
	if len(f.dCache) != e.n {
		f.dCache = make([]int, e.n)
		f.dVer = -1
	}
	if f.dVer != e.structVer {
		e.bfs(w, f.dCache, []int{f.hex}, nil)
		f.dVer = e.structVer
	}
	return f.dCache
}

func (e *pvpEngine) syncFromWorld(w *World) {
	e.turn = int(w.turn)
	e.maxTurn = int(w.rules.MaxTurns)
	if e.maxTurn <= 0 {
		e.maxTurn = 1000
	}
	e.bank = int(w.bank)
	e.players = max(2, w.numPlayers)

	// Register any newly discovered fields (also keeps unknown-terrain modes safe).
	for _, fid := range w.fields {
		if e.fieldID[fid] < 0 {
			e.fieldID[fid] = len(e.fields)
			e.fields = append(e.fields, pField{
				hex:   fid,
				stock: int(w.resources[fid]),
				prev:  int(w.resources[fid]),
			})
		}
	}

	newTurn := e.turn > e.lastTurn
	if newTurn {
		if e.lastTurn >= 0 {
			dep := e.bank - (e.lastBank - e.lastSpend)
			if dep < 0 {
				dep = 0
			}
			e.income = 0.92*e.income + 0.08*float64(dep)
		} else {
			spentEst := max(0, len(w.ourBees)-3)*int(w.rules.BeeCost) + max(0, len(w.ourHives)-1)*int(w.rules.HiveCost+w.rules.BeeCost)
			e.income = math.Max(0.35, math.Min(3.5, 1.25*float64(e.bank+spentEst)/float64(max(1, e.turn))))
		}
		// Decay spatial heat, prey, and enemy-visit maps.
		for i := 0; i < e.n; i++ {
			e.heat[i] *= e.cfg.HeatDecay
			if e.heat[i] < 0.005 {
				e.heat[i] = 0
			}
			e.prey[i] *= e.cfg.PreyDecay
			if e.prey[i] < 0.005 {
				e.prey[i] = 0
			}
			e.enemyVisit[i] *= e.cfg.WallDecay
			if e.enemyVisit[i] < 0.005 {
				e.enemyVisit[i] = 0
			}
			e.adjE[i] = 0
			e.pillar[i] = false
		}
	}

	// Copy unit slices deterministically.
	e.hives = append(e.hives[:0], w.ourHives...)
	if len(e.hives) > e.startHives {
		e.openBuilt = true
	}
	e.enemyHives = append(e.enemyHives[:0], w.enemyAllHives...)
	e.enemyBees = append(e.enemyBees[:0], w.enemyBees...)
	if u := e.enemyUnits(w, 0); u > e.estEnemyUnits {
		e.estEnemyUnits = u
	}
	e.walls = append(e.walls[:0], w.enemyWalls...)

	// Update stay counts & enemy heat/prey observations.
	for i := 0; i < e.n; i++ {
		if w.visible[i] {
			if ent := w.entity[i]; ent != nil && ent.Player != w.player && ent.Type == arena.BEE {
				e.stay[i] = w.enemyStay[i]
				if e.stay[i] >= e.cfg.PillarTurns {
					e.pillar[i] = true
				}
				if newTurn {
					// Spread heat up to HeatRange around enemy bee.
					e.heat[i] = math.Max(e.heat[i], 1.0)
					e.enemyVisit[i] = math.Min(10.0, e.enemyVisit[i]+1.0)
					if ent.HasFlower {
						e.prey[i] += 1.0
					}
				}
				for d := 0; d < 6; d++ {
					if nb := w.adj[i][d]; nb >= 0 {
						e.adjE[nb]++
					}
				}
			} else {
				e.stay[i] = 0
			}
		} else if w.enemyStay[i] == 0 {
			e.stay[i] = 0
		}
	}
	if newTurn {
		// Propagate enemy bee heat.
		hr := float64(e.cfg.HeatRange)
		for _, eb := range e.enemyBees {
			for i := 0; i < e.n; i++ {
				if d := e.hexDist(w, eb, i); d >= 1 && d < e.cfg.HeatRange {
					v := 1.0 - float64(d)/math.Max(1.0, hr)
					if v > e.heat[i] {
						e.heat[i] = v
					}
				}
			}
		}
	}

	// Update field visibility, snipe/grab Bayesian stats, and enemy occupation.
	for fi := range e.fields {
		f := &e.fields[fi]
		f.prev = f.stock
		f.seenNow = w.visible[f.hex]
		if f.seenNow {
			f.stock = int(w.resources[f.hex])
			if newTurn && f.sealIn {
				e.sealExpo++
				if f.seen == e.turn-1 && f.occ == 0 && f.prev == 1 && f.stock == 0 {
					e.sealHit++
				}
			}
			if newTurn && f.seen == e.turn-1 && f.occ != 1 {
				if f.occ == 0 && f.prev == 1 && f.stock == 0 && f.heat > 0.05 {
					e.taken++
				}
				if f.gExp {
					f.gExp = false
					e.gExpo++
					if ent := w.entity[f.hex]; ent != nil && ent.Type == arena.BEE && ent.Player != w.player {
						e.gEnter++
					}
				}
			}
			f.lastSeen = f.seen
			f.seen = e.turn
		}
		f.occ = 0
		if ent := w.entity[f.hex]; ent != nil && ent.Type == arena.BEE {
			if ent.Player == w.player {
				f.occ = 1
			} else {
				f.occ = 2
				if f.enemyOn != e.turn-1 {
					f.enemyFor = 0
					f.grabCared = f.cared
				}
				if newTurn {
					f.enemyFor++
					if f.enemyFor == 3 && f.grabCared && w.resources[f.hex] > 0 {
						e.grabbed++
					}
				}
				f.enemyOn = e.turn
			}
		} else if !f.seenNow && f.seen > 0 && f.enemyOn == f.seen && e.turn-f.seen < 40 {
			f.occ = 2
		}
	}
	for fi := range e.fields {
		e.fields[fi].took = 0
	}
	invisEnemyOnFields := 0
	for fi := range e.fields {
		if e.fields[fi].occ == 2 && !e.fields[fi].seenNow && e.fields[fi].enemyFor >= e.cfg.PillarTurns {
			invisEnemyOnFields++
		}
	}
	if u := e.enemyUnits(w, invisEnemyOnFields); u > e.estEnemyUnits {
		e.estEnemyUnits = u
	}

	// Rebuild bees slice & match previous turn identity for stickiness + rob/relay accounting.
	for i := range e.beeAt {
		e.beeAt[i] = -1
	}
	nBees := len(w.ourBees)
	e.bees = e.bees[:0]
	for idx, bh := range w.ourBees {
		ent := w.entity[bh]
		fl := ent != nil && ent.HasFlower
		e.beeAt[bh] = idx
		e.bees = append(e.bees, pBee{
			at:        bh,
			id:        idx,
			flower:    fl,
			memHex:    -1,
			memLastAt: -1,
			memTrip:   -1,
			thex:      -1,
			goal:      -1,
			moveTo:    -1,
		})
	}
	if len(e.prevBees) > 0 {
		prevAt := make(map[int]int, len(e.prevBees))
		prevTo := make(map[int]int, len(e.prevBees))
		for pi, pb := range e.prevBees {
			prevAt[pb.hex] = pi
			if pb.to >= 0 {
				prevTo[pb.to] = pi
			}
		}
		var memChain func(hex int, depth int) int
		memChain = func(hex int, depth int) int {
			atIdx, hasAt := prevAt[hex]
			toIdx, hasTo := prevTo[hex]
			if !hasTo {
				if hasAt {
					return atIdx
				}
				return -1
			}
			if !hasAt {
				return toIdx
			}
			if depth > len(e.prevBees) {
				return atIdx
			}
			q := e.prevBees[atIdx].to
			if q >= 0 && q != hex && e.beeAt[q] >= 0 && memChain(q, depth+1) == atIdx {
				return toIdx
			}
			return atIdx
		}
		for bi := range e.bees {
			pi := memChain(e.bees[bi].at, 0)
			if pi < 0 {
				continue
			}
			pb := e.prevBees[pi]
			e.bees[bi].memTask = pb.task
			e.bees[bi].memHex = pb.thex
			e.bees[bi].memRate = pb.rate
			e.bees[bi].memLastAt = pb.hex
			e.bees[bi].memWork = pb.work
			if pb.wanted && pb.hex == e.bees[bi].at {
				e.bees[bi].memStuck = pb.stuck + 1
			}
			e.bees[bi].memWaited = pb.waited
			if pb.forageFi >= 0 && e.bees[bi].flower {
				e.bees[bi].memTrip = pb.forageFi
			} else if pb.flower && e.bees[bi].flower {
				e.bees[bi].memTrip = pb.trip
			} else {
				e.bees[bi].memTrip = -1
			}
			if newTurn && pb.idleLate {
				e.idleTries++
				if e.bees[bi].flower {
					e.idleGot++
				}
			}
			if newTurn && pb.flower && !pb.delivered && pb.adjE > 0 {
				wasRelayed := false
				for _, pr := range e.prevRelays {
					if pr.donor == pb.hex {
						wasRelayed = true
						break
					}
				}
				if !wasRelayed {
					e.carryExpo++
					if !e.bees[bi].flower {
						e.robbed++
					}
				}
			}
		}
		if newTurn && !e.openBuilt && e.lastTurn >= 0 {
			spawnCount := max(0, len(e.bees)-len(e.prevBees)+max(0, len(e.hives)-e.lastHives))
			if n := e.lastSpawns - spawnCount; n > 0 {
				e.openNoBee += n
			}
		}
		if newTurn && len(e.prevRelays) > 0 {
			for _, pr := range e.prevRelays {
				e.relTries++
				if ri := e.beeAt[pr.relayer]; ri >= 0 && e.bees[ri].flower {
					e.relGot++
				}
			}
		}
	}
	if nBees == 0 {
		e.bees = nil
	}
	for i := 0; i < e.n; i++ {
		if !e.pillar[i] && w.visible[i] {
			if ent := w.entity[i]; ent != nil && ent.Player == w.player && ent.Type == arena.BEE {
				if fi := e.fieldID[i]; fi >= 0 && e.fields[fi].alive && e.fields[fi].stock >= 2 && (!ent.HasFlower || e.handIn(w, i)) {
					e.pillar[i] = true
				}
			}
		}
	}

	// Bump structVer when static obstacles or pillars change.
	if len(e.hives) != e.lastHives || len(e.walls) != e.lastWalls || newTurn {
		e.structVer++
		e.lastHives = len(e.hives)
		e.lastWalls = len(e.walls)
	}

	e.refreshDistances(w)
	e.lastTurn = e.turn
}

func (e *pvpEngine) inheritFromSolo(w *World, activeSites []int, prevGoal map[int]int) {
	if len(w.ourHives) < 1 || len(activeSites) == 0 || int(w.bank) < int(w.rules.HiveCost)-6 {
		return
	}
	s0 := activeSites[0]
	if s0 < 0 || s0 >= e.n || !e.isPassable(w, s0) || w.isAdjacentToOurHive(s0) {
		return
	}
	if ent := w.entity[s0]; ent != nil && ent.Player != w.player && e.pillar[s0] {
		return
	}
	e.bfsFromHexes(w, e.siteDist, []int{s0})

	builder := -1
	for _, bh := range w.ourBees {
		if prevGoal != nil && prevGoal[bh] == s0 {
			builder = bh
			break
		}
	}
	if builder < 0 {
		bestD := pvpInf
		for _, bh := range w.ourBees {
			if d := e.siteDist[bh]; d < bestD {
				bestD = d
				builder = bh
			}
		}
	}
	if builder < 0 || e.siteDist[builder] > 6 {
		return
	}
	e.site = s0
	e.siteVer = 1
	e.prevBees = e.prevBees[:0]
	for _, bh := range w.ourBees {
		if bh == builder {
			e.prevBees = append(e.prevBees, prevBeeSnap{
				hex:      bh,
				to:       -1,
				task:     ptBuild,
				thex:     s0,
				rate:     1.0,
				forageFi: -1,
				trip:     -1,
			})
		} else {
			e.prevBees = append(e.prevBees, prevBeeSnap{
				hex:      bh,
				to:       -1,
				task:     ptIdle,
				thex:     -1,
				forageFi: -1,
				trip:     -1,
			})
		}
	}
}

func (e *pvpEngine) heatAt(h int) float64 {
	v := e.heat[h]
	if e.cfg.BaseHeat > 0 && e.ehome[h] < pvpInf {
		d := float64(max(0, e.ehome[h]-1))
		if bh := e.cfg.BaseHeat * (1.0 - d/math.Max(1.0, e.cfg.BaseRange)); bh > v {
			v = bh
		}
	}
	return v
}

func (e *pvpEngine) refreshDistances(w *World) {
	e.bfsFromHexes(w, e.home, e.hives)

	e.bfsPassable(w, e.ehome, e.enemyHives, false)
	var movingEmpty []int
	for _, eb := range e.enemyBees {
		if ent := w.entity[eb]; ent != nil && !ent.HasFlower && !e.pillar[eb] {
			movingEmpty = append(movingEmpty, eb)
		}
	}
	e.bfsPassable(w, e.raid, movingEmpty, false)

	hazardPen := int(math.Round(e.cfg.Danger * 4.0))
	if e.cfg.DangerPath && len(e.enemyBees) > 0 {
		e.bfsWeighted(w, e.danger, e.hives, false, e.cfg.WallSteps, hazardPen)
	} else {
		for i := 0; i < e.n; i++ {
			if e.home[i] >= pvpInf {
				e.danger[i] = pvpInf
			} else {
				e.danger[i] = e.home[i] * 4
			}
		}
	}
	if len(e.walls) > 0 {
		e.bfsWeighted(w, e.wallDist, e.hives, true, e.cfg.WallSteps, 0)
	} else {
		copy(e.wallDist, e.home)
	}
}

// enemyUnits: the enemy units seen (bees and hives) plus extra; with
// UnitsPerPlayer, those of the opponent with the most, plus extra.
func (e *pvpEngine) enemyUnits(w *World, extra int) int {
	if !e.cfg.UnitsPerPlayer {
		return len(e.enemyBees) + extra + len(e.enemyHives)
	}
	var per [8]int
	best := 0
	for _, list := range [2][]int{e.enemyBees, e.enemyHives} {
		for _, h := range list {
			if ent := w.entity[h]; ent != nil && int(ent.Player) >= 0 && int(ent.Player) < len(per) {
				per[ent.Player]++
				best = max(best, per[ent.Player])
			}
		}
	}
	return best + extra
}
