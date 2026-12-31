/*
Copyright 2026.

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

package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	// Import all Kubernetes client auth plugins (e.g. Azure, GCP, OIDC, etc.)
	// to ensure that exec-entrypoint and run can make use of them.
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/kubernetes"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/certwatcher"
	ctrlclient "sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	aiv1alpha1 "github.com/kubemoot/kubemoot/operator/api/v1alpha1"
	"github.com/kubemoot/kubemoot/operator/internal/busacct"
	"github.com/kubemoot/kubemoot/operator/internal/controller"
	"github.com/kubemoot/kubemoot/operator/internal/crewactivity"
	kubemootnats "github.com/kubemoot/kubemoot/operator/internal/nats"
	"github.com/kubemoot/kubemoot/operator/internal/netpol"
	"github.com/kubemoot/kubemoot/operator/internal/notifications"
	"github.com/kubemoot/kubemoot/operator/internal/recruitintake"
	"github.com/kubemoot/kubemoot/operator/internal/retention"
	"github.com/kubemoot/kubemoot/operator/internal/retrievalcheck"
	kubemootscheduler "github.com/kubemoot/kubemoot/operator/internal/scheduler"
	"github.com/kubemoot/kubemoot/operator/internal/vectorstore"
	kubemootwebhook "github.com/kubemoot/kubemoot/operator/internal/webhook"
	"github.com/kubemoot/kubemoot/operator/pkg/generalquestions"
	"github.com/kubemoot/kubemoot/operator/pkg/identity"
	"github.com/kubemoot/kubemoot/operator/pkg/mootstore"
	// +kubebuilder:scaffold:imports
)

const (
	tlsCertFile = "tls.crt"
	tlsKeyFile  = "tls.key"

	// registerFailMsg is logged when the manager refuses a runnable.
	registerFailMsg = "unable to register runnable"
)

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))

	utilruntime.Must(aiv1alpha1.AddToScheme(scheme))
	// +kubebuilder:scaffold:scheme
}

// controllerSetup pairs a controller name with its setup function.
type controllerSetup struct {
	name    string
	setupFn func(ctrl.Manager) error
}

// mustSetupControllers registers each controller with the manager,
// logging and exiting on any failure.
func mustSetupControllers(mgr ctrl.Manager, controllers []controllerSetup) {
	for _, c := range controllers {
		if err := c.setupFn(mgr); err != nil {
			setupLog.Error(err, "unable to create controller", "controller", c.name)
			os.Exit(1)
		}
	}
}

// runnableSetup pairs a runnable's description with the runnable.
type runnableSetup struct {
	name     string
	runnable manager.Runnable
}

// mustAddInstallCA returns the install CA the environment describes and registers its
// publisher, or returns nil when none is configured.
func mustAddInstallCA(mgr ctrl.Manager) *controller.InstallCA {
	installCA := controller.InstallCAFromEnv(mgr.GetClient(), os.Getenv)
	if installCA == nil {
		return nil
	}
	if err := mgr.Add(installCA); err != nil {
		setupLog.Error(err, "unable to register the install CA publisher")
		os.Exit(1)
	}
	return installCA
}

// mustAddBrokerCertificate registers the issuer of the liaison's account broker certificate when
// the chart names the broker, and does nothing otherwise.
func mustAddBrokerCertificate(mgr ctrl.Manager, installCA *controller.InstallCA) {
	issuer := controller.BrokerCertificateFromEnv(installCA, os.Getenv)
	if issuer == nil {
		return
	}
	if err := mgr.Add(issuer); err != nil {
		setupLog.Error(err, "unable to register the account broker certificate issuer")
		os.Exit(1)
	}
}

// mustAddRunnables registers the operator's non-controller runnables, logging
// and exiting on any failure.
// mustAddRecruitIntake adds the recruit intake as a runnable, so its deliveries run in the manager's context,
// and exits on failure.
func mustAddRecruitIntake(mgr ctrl.Manager, pool *kubemootnats.Pool) *recruitintake.Intake {
	intake := &recruitintake.Intake{
		Client:      mgr.GetClient(),
		Subscribers: func(ns string) recruitintake.Subscriber { return pool.In(ns) },
	}
	if err := mgr.Add(intake); err != nil {
		setupLog.Error(err, "unable to add the recruit intake")
		os.Exit(1)
	}
	return intake
}

func mustAddRunnables(
	mgr ctrl.Manager, pool *kubemootnats.Pool, bm *busacct.Manager, reports reportsAPIFlags,
	installCA *controller.InstallCA, crewCaughtUp *crewactivity.CaughtUp,
) {
	natsPublisher := pool.Cluster()
	kube, err := kubernetes.NewForConfig(mgr.GetConfig())
	if err != nil {
		setupLog.Error(err, "unable to create the Kubernetes client for access reviews")
		os.Exit(1)
	}
	reportServer := &controller.ReportServer{
		Client:        mgr.GetClient(),
		CrewReader:    mgr.GetAPIReader(),
		Pool:          pool,
		Memory:        mootStore[controller.MemoryExporter](),
		Edit:          mootStore[controller.MemoryEditor](),
		Conversations: pool,
		Owners:        pool,
		// The report service is reachable by any pod; every endpoint checks the
		// caller's token and RBAC before it answers.
		Auth: controller.NewReviewAuthorizer(kube),
		// A crew's subscriber exports their own conversation with their own token.
		Subscribers: controller.NewSubscriberDirectory(mgr.GetClient()),
		// A person signed in at the liaison's door exports their own conversation with the door's assertion.
		Hops: controller.NewHopDirectory(mgr.GetClient()),
		Addr: ":8082",
		// The service carries callers' bearer tokens, so it serves TLS from the install CA.
		Certificate:   controller.ReportCertificate(installCA, os.Getenv),
		AllowInsecure: os.Getenv(controller.EnvReportAllowInsecure) == "true",
	}
	runnables := []runnableSetup{
		// Agent self-scheduling poller. Reads the kubemoot_scheduled KV bucket
		// every 30s and publishes thread_start for any due records.
		{"scheduler poller", kubemootscheduler.New(pool, crewScopes(mgr.GetClient()))},
		// Removes each crew's expired conversations, facts and messages on the crew's
		// retention schedule and records what it removed in the Crew status.
		{"crew retention cleanup", &retention.Runner{
			Client: mgr.GetClient(),
			Cleaner: &retention.Cleaner{Stores: func(ns string) retention.Store { return pool.In(ns) },
				Crews: crewNamesOf(mgr.GetClient()), Now: time.Now},
			Active: pool.Configured,
		}},
		// NotificationSink dispatcher. Subscribes to kubemoot.discuss.> and
		// fires per-crew webhooks on concern signals. Leader-elected so only
		// one operator pod dispatches at a time.
		{"notifications dispatcher", &notifications.Dispatcher{
			Client:        mgr.GetClient(),
			Publishers:    func(ns string) notifications.DurableSubscriber { return pool.In(ns) },
			Crews:         crewScopes(mgr.GetClient()),
			DashboardBase: os.Getenv("KUBEMOOT_DASHBOARD_BASE"),
		}},
		// Records the open threads, last activity and write-up of each ephemeral crew from its settle
		// signals on the bus, on the crew's status. Leader-elected so one operator pod writes.
		{"crew activity tracker", &crewactivity.Tracker{
			Client:      mgr.GetClient(),
			Reader:      mgr.GetAPIReader(),
			Subscribers: func(ns string) crewactivity.Subscriber { return pool.In(ns) },
			Crews:       ephemeralCrews(mgr.GetClient()),
			CaughtUp:    crewCaughtUp,
		}},
		// Removes the Kubernetes MCP bindings earlier releases made: the cluster-wide one, and
		// the per-namespace ones made from namespace labels. Crew charts grant that access now.
		{"legacy kubernetes binding cleanup", manager.RunnableFunc(func(ctx context.Context) error {
			// Best effort: a failed cleanup is logged and retried at the next start, and does
			// not stop the operator.
			if err := controller.RemoveLegacyKubernetesBinding(ctx, mgr.GetAPIReader(), mgr.GetClient()); err != nil {
				setupLog.Error(err, "could not remove the legacy Kubernetes MCP binding")
			}
			if err := controller.RemoveReadConsentBindings(ctx, mgr.GetAPIReader(), mgr.GetClient()); err != nil {
				setupLog.Error(err, "could not remove the namespace read-consent bindings")
			}
			return nil
		})},
		// Deletes server-state entries no ModelServer owns, once at start.
		{"server state sweep", &controller.ServerStateSweeper{
			Reader: mgr.GetAPIReader(),
			Store:  natsPublisher,
		}},
		// Logs each connection a break-glass credential makes, from the server's connection events.
		{"break-glass audit", manager.RunnableFunc(func(ctx context.Context) error {
			return runWithRetry(ctx, "break-glass audit", func(ctx context.Context) error {
				return bm.WatchConnections(ctx, func(msg string, kv ...any) { setupLog.Info(msg, kv...) })
			})
		})},
		// On-demand fitness report server: generates the XLSX fresh from transcripts
		// on each download (no pre-baked artifact), so every report reflects the
		// currently deployed generator. The dashboard's download endpoint proxies here.
		{"fitness report server", reportServer},
	}
	for _, r := range runnables {
		if err := mgr.Add(r.runnable); err != nil {
			setupLog.Error(err, registerFailMsg, "runnable", r.name)
			os.Exit(1)
		}
	}
	mustAddAggregatedReports(mgr, reportServer, kube, reports)
}

// reportsAPIFlags says where the aggregated report API listens and which certificate it serves.
type reportsAPIFlags struct {
	addr     string
	certPath string
	certName string
	certKey  string
	http2    bool
}

// everyReplica runs a runnable on every replica, the leader or not.
type everyReplica struct{ manager.Runnable }

func (everyReplica) NeedLeaderElection() bool { return false }

// mustAddAggregatedReports serves the report endpoints as an aggregated API when an address
// is given: the API server forwards the callers it authenticated (any kubeconfig) and the
// caller's own RBAC decides. With no address nothing listens and the plain report service
// is unchanged.
func mustAddAggregatedReports(
	mgr ctrl.Manager, reports *controller.ReportServer, kube kubernetes.Interface, f reportsAPIFlags,
) {
	if f.addr == "" {
		return
	}
	watcher := setupCertWatcher(f.certPath, f.certName, f.certKey, "reports-api")
	if watcher == nil {
		setupLog.Error(errors.New("--reports-api-cert-path is required"), "the aggregated report API needs a certificate")
		os.Exit(1)
	}
	for _, r := range []runnableSetup{
		{"reports-api certificate watcher", watcher},
		{"aggregated report API", &controller.AggregatedReportServer{
			Reports: reports, Trust: identity.NewRequestHeaderTrust(nil), Client: kube,
			Certificate: watcher.GetCertificate, Addr: f.addr, EnableHTTP2: f.http2,
		}},
	} {
		if err := mgr.Add(everyReplica{r.runnable}); err != nil {
			setupLog.Error(err, registerFailMsg, "runnable", r.name)
			os.Exit(1)
		}
	}
}

// mustAddModelLifecycleServer registers the server that answers agents asking over
// NATS to make a model ready (wake its vLLM server) or release it (sleep): the engine
// adapter is the one place that wakes and sleeps. Leader-elected, so one operator answers.
func mustAddModelLifecycleServer(
	mgr ctrl.Manager, natsPublisher *kubemootnats.Publisher, servers *controller.ModelServerReconciler,
) {
	server := &controller.ModelLifecycleServer{
		Reader:     mgr.GetAPIReader(),
		Subscriber: natsPublisher,
		Refresher:  servers,
	}
	if err := mgr.Add(server); err != nil {
		setupLog.Error(err, registerFailMsg, "runnable", "model lifecycle server")
		os.Exit(1)
	}
	// Publishes every server's state once the bus is ready, so a draining mark a previous
	// operator left mid-switch is overwritten at start.
	republisher := &controller.ServerStateRepublisher{
		Reader:  mgr.GetAPIReader(),
		Servers: servers,
		Ready:   func() error { return natsPublisher.BucketsReady(controller.ServerStateBucket) },
	}
	if err := mgr.Add(republisher); err != nil {
		setupLog.Error(err, registerFailMsg, "runnable", "server state republisher")
		os.Exit(1)
	}
}

// webhookSetup names a CRD and registers its validating webhook.
type webhookSetup struct {
	name     string
	register func(ctrl.Manager) error
}

// validatingWebhook builds the registration for one CRD's typed validator.
func validatingWebhook[T runtime.Object](name string, obj T, validator admission.Validator[T]) webhookSetup {
	return webhookSetup{name: name, register: func(mgr ctrl.Manager) error {
		return ctrl.NewWebhookManagedBy(mgr, obj).WithValidator(validator).Complete()
	}}
}

// mustSetupWebhooks registers each validating webhook with the manager,
// logging and exiting on any failure.
func mustSetupWebhooks(mgr ctrl.Manager) {
	kube, err := kubernetes.NewForConfig(mgr.GetConfig())
	if err != nil {
		setupLog.Error(err, "unable to create the Kubernetes client for access reviews")
		os.Exit(1)
	}
	webhooks := []webhookSetup{
		validatingWebhook("Agent", &aiv1alpha1.Agent{},
			&kubemootwebhook.AgentValidator{Crews: mgr.GetAPIReader(), Authorizer: identity.Reviewer{Client: kube}}),
		validatingWebhook("PromptModule", &aiv1alpha1.PromptModule{},
			&kubemootwebhook.PromptModuleValidator{Base: mgr.GetAPIReader(), BaseNamespace: controller.OperatorNamespace()}),
		validatingWebhook("MCPServer", &aiv1alpha1.MCPServer{}, &kubemootwebhook.MCPServerValidator{}),
		validatingWebhook("RAGSource", &aiv1alpha1.RAGSource{}, &kubemootwebhook.RAGSourceValidator{}),
		validatingWebhook("Crew", &aiv1alpha1.Crew{}, &kubemootwebhook.CrewValidator{Agents: mgr.GetAPIReader()}),
		validatingWebhook("CrewFitness", &aiv1alpha1.CrewFitness{}, &kubemootwebhook.CrewFitnessValidator{}),
		validatingWebhook("CrewSchedulingPolicy", &aiv1alpha1.CrewSchedulingPolicy{},
			&kubemootwebhook.CrewSchedulingPolicyValidator{}),
	}
	for _, w := range webhooks {
		if err := w.register(mgr); err != nil {
			setupLog.Error(err, "unable to create webhook", "webhook", w.name)
			os.Exit(1)
		}
	}
	setupLog.Info("Registered validating webhooks for Agent, Crew, CrewFitness, CrewSchedulingPolicy, " +
		"MCPServer, RAGSource")
}

// managerFlags holds all parsed command-line flags.
type managerFlags struct {
	metricsAddr          string
	metricsCertPath      string
	metricsCertName      string
	metricsCertKey       string
	webhookCertPath      string
	webhookCertName      string
	webhookCertKey       string
	enableLeaderElection bool
	sandboxReadRoles     string
	idleWindow           time.Duration
	writeupWindow        time.Duration
	maxThreadAge         time.Duration
	leaseDuration        time.Duration
	renewDeadline        time.Duration
	retryPeriod          time.Duration
	probeAddr            string
	secureMetrics        bool
	enableHTTP2          bool
	reports              reportsAPIFlags
	toolAuthz            toolAuthzFlags
}

// parseFlags registers and parses all command-line flags.
func parseFlags() managerFlags {
	var f managerFlags
	flag.StringVar(&f.metricsAddr, "metrics-bind-address", "0", "The address the metrics endpoint binds to. "+
		"Use :8443 for HTTPS or :8080 for HTTP, or leave as 0 to disable the metrics service.")
	flag.StringVar(&f.probeAddr, "health-probe-bind-address", ":8081", "The address the probe endpoint binds to.")
	flag.BoolVar(&f.enableLeaderElection, "leader-elect", false,
		"Enable leader election for controller manager. "+
			"Enabling this will ensure there is only one active controller manager.")
	// Defaults are generous to tolerate brief control-plane API hiccups
	// (homelab observed: 5s timeouts on lease renew → operator pod crashes
	// → CrashLoopBackOff). controller-runtime defaults are 15s/10s/2s
	// which are too aggressive for an intermittent network.
	flag.DurationVar(&f.leaseDuration, "leader-lease-duration", 60*time.Second,
		"How long a non-leader will wait before attempting to acquire leadership.")
	flag.DurationVar(&f.renewDeadline, "leader-renew-deadline", 50*time.Second,
		"How long the current leader will retry to renew its leadership before giving up.")
	flag.DurationVar(&f.retryPeriod, "leader-retry-period", 10*time.Second,
		"How often clients should poll the lease.")
	flag.BoolVar(&f.secureMetrics, "metrics-secure", true,
		"If set, the metrics endpoint is served securely via HTTPS. Use --metrics-secure=false to use HTTP instead.")
	flag.DurationVar(&f.idleWindow, "ephemeral-idle-window", controller.DefaultIdleWindow,
		"How long an ephemeral crew with no idleWindow of its own is idle before it retires "+
			"(no open thread, its last turn settled).")
	flag.DurationVar(&f.writeupWindow, "ephemeral-writeup-safety-window", controller.DefaultWriteupSafetyWindow,
		"The longest the operator waits for a retiring crew's write-up before it ends the retirement "+
			"as no-writeup. A safety net.")
	flag.DurationVar(&f.maxThreadAge, "ephemeral-max-thread-age", controller.DefaultMaxThreadAge,
		"The longest an open discussion thread holds an ephemeral crew non-idle (a safety net for a lost close).")
	flag.StringVar(&f.sandboxReadRoles, "fitness-sandbox-read-roles", "view",
		"Comma-separated ClusterRoles a CrewFitnessSuite may name in spec.sandboxReadRole. The chart renders it from "+
			"the same value as the ClusterRole that lets the operator bind them.")
	flag.StringVar(&f.webhookCertPath, "webhook-cert-path", "", "The directory that contains the webhook certificate.")
	flag.StringVar(&f.webhookCertName, "webhook-cert-name", tlsCertFile, "The name of the webhook certificate file.")
	flag.StringVar(&f.webhookCertKey, "webhook-cert-key", tlsKeyFile, "The name of the webhook key file.")
	flag.StringVar(&f.metricsCertPath, "metrics-cert-path", "",
		"The directory that contains the metrics server certificate.")
	flag.StringVar(&f.metricsCertName, "metrics-cert-name", tlsCertFile,
		"The name of the metrics server certificate file.")
	flag.StringVar(&f.metricsCertKey, "metrics-cert-key", tlsKeyFile, "The name of the metrics server key file.")
	flag.StringVar(&f.reports.addr, "reports-api-bind-address", "",
		"The address the aggregated report API (reports.kubemoot.ai) binds to, such as :8444. Empty disables it.")
	flag.StringVar(&f.reports.certPath, "reports-api-cert-path", "",
		"The directory that contains the aggregated report API's serving certificate.")
	flag.StringVar(&f.reports.certName, "reports-api-cert-name", tlsCertFile,
		"The name of the report API certificate file.")
	flag.StringVar(&f.reports.certKey, "reports-api-cert-key", tlsKeyFile, "The name of the report API key file.")
	registerToolAuthzFlags(&f.toolAuthz)
	flag.BoolVar(&f.enableHTTP2, "enable-http2", false,
		"If set, HTTP/2 will be enabled for the metrics and webhook servers")
	opts := zap.Options{Development: true}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()
	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))
	return f
}

// buildTLSOpts returns base TLS options, disabling HTTP/2 unless explicitly enabled.
func buildTLSOpts(enableHTTP2 bool) []func(*tls.Config) {
	var tlsOpts []func(*tls.Config)
	if !enableHTTP2 {
		tlsOpts = append(tlsOpts, func(c *tls.Config) {
			setupLog.Info("disabling http/2")
			c.NextProtos = []string{"http/1.1"}
		})
	}
	return tlsOpts
}

// setupCertWatcher creates a certificate watcher for the given cert directory,
// returning nil if the path is empty.
func setupCertWatcher(certPath, certName, certKey, label string) *certwatcher.CertWatcher {
	if len(certPath) == 0 {
		return nil
	}
	setupLog.Info("Initializing "+label+" certificate watcher using provided certificates",
		label+"-cert-path", certPath, label+"-cert-name", certName, label+"-cert-key", certKey)
	watcher, err := certwatcher.New(
		filepath.Join(certPath, certName),
		filepath.Join(certPath, certKey),
	)
	if err != nil {
		setupLog.Error(err, "Failed to initialize "+label+" certificate watcher")
		os.Exit(1)
	}
	return watcher
}

// mustAddCertWatcher adds a certificate watcher to the manager if non-nil.
func mustAddCertWatcher(mgr ctrl.Manager, watcher *certwatcher.CertWatcher, label string) {
	if watcher == nil {
		return
	}
	setupLog.Info("Adding " + label + " certificate watcher to manager")
	if err := mgr.Add(watcher); err != nil {
		setupLog.Error(err, "unable to add "+label+" certificate watcher to manager")
		os.Exit(1)
	}
}

// The secure metrics endpoint authenticates callers with TokenReview and authorizes
// them with SubjectAccessReview.
// +kubebuilder:rbac:groups=authentication.k8s.io,resources=tokenreviews,verbs=create
// +kubebuilder:rbac:groups=authorization.k8s.io,resources=subjectaccessreviews,verbs=create

// withLeaderElection sets the leader election options. The leader releases its lease
// when it stops, so a rollout hands over in seconds instead of waiting out the lease;
// this is safe because main exits as soon as the manager returns.
func withLeaderElection(o ctrl.Options, f managerFlags) ctrl.Options {
	o.LeaderElection = f.enableLeaderElection
	o.LeaderElectionID = "7b551ae9.kubemoot.ai"
	o.LeaderElectionReleaseOnCancel = true
	o.LeaseDuration = &f.leaseDuration
	o.RenewDeadline = &f.renewDeadline
	o.RetryPeriod = &f.retryPeriod
	return o
}

// runSubcommand runs "bus-init", the one subcommand, and reports whether it handled the arguments.
func runSubcommand(args []string) bool {
	if len(args) < 2 || args[1] != "bus-init" {
		return false
	}
	if err := runBusInit(args[2:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "bus-init:", err)
		os.Exit(1)
	}
	return true
}

func main() {
	if runSubcommand(os.Args) {
		return
	}
	runOperator()
}

// mustIndexCrews registers the Crew field indexes the controllers read, or exits.
func mustIndexCrews(mgr ctrl.Manager) {
	if err := controller.IndexCrewSchedulingPolicyRef(context.Background(), mgr.GetFieldIndexer()); err != nil {
		setupLog.Error(err, "unable to index Crews by spec.schedulingPolicyRef")
		os.Exit(1)
	}
}

// runOperator runs the controller manager until it is stopped.
func runOperator() {
	f := parseFlags()
	tlsOpts := buildTLSOpts(f.enableHTTP2)

	webhookCertWatcher := setupCertWatcher(f.webhookCertPath, f.webhookCertName, f.webhookCertKey, "webhook")
	webhookTLSOpts := tlsOpts
	if webhookCertWatcher != nil {
		webhookTLSOpts = append(webhookTLSOpts, func(config *tls.Config) {
			config.GetCertificate = webhookCertWatcher.GetCertificate
		})
	}
	webhookServer := webhook.NewServer(webhook.Options{TLSOpts: webhookTLSOpts})

	metricsServerOptions := metricsserver.Options{
		BindAddress:   f.metricsAddr,
		SecureServing: f.secureMetrics,
		TLSOpts:       tlsOpts,
	}
	if f.secureMetrics {
		metricsServerOptions.FilterProvider = filters.WithAuthenticationAndAuthorization
	}
	metricsCertWatcher := setupCertWatcher(f.metricsCertPath, f.metricsCertName, f.metricsCertKey, "metrics")
	if metricsCertWatcher != nil {
		metricsServerOptions.TLSOpts = append(metricsServerOptions.TLSOpts, func(config *tls.Config) {
			config.GetCertificate = metricsCertWatcher.GetCertificate
		})
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), withLeaderElection(ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsServerOptions,
		WebhookServer:          webhookServer,
		HealthProbeBindAddress: f.probeAddr,
	}, f))
	if err != nil {
		setupLog.Error(err, "unable to start manager")
		os.Exit(1)
	}

	// The Crews that name a scheduling policy are found through this index by the Crew, Agent and
	// CrewSchedulingPolicy controllers, so it is registered once, before any of them.
	mustIndexCrews(mgr)

	// Create shared config cache for KubemootConfig and load the singleton before any
	// controller runs: the API reader bypasses the informer cache, which has not
	// started yet. Otherwise the first Agent or RAGSource reconcile after an operator
	// restart would build its Deployment from fallback images with no pull secret.
	configCache := controller.NewConfigCache()
	if err := configCache.Prime(context.Background(), mgr.GetAPIReader()); err != nil {
		setupLog.Error(err, "unable to load KubemootConfig at startup; using fallback defaults until it reconciles")
	}

	// The bus: the operator signs one NATS account per namespace and one for the cluster-wide
	// services, and reaches each through a connection of its own. No-op when NATS_URL is not set.
	busManager, natsPool, closeBus := mustSetupBus(mgr)
	crewCaughtUp := crewactivity.NewCaughtUp()
	defer closeBus()
	natsPublisher := natsPool.Cluster()
	busStates := controller.NewBusStates()
	budgetKV := kubemootnats.BudgetKV{P: natsPublisher}
	budgetEvents := mustAddBudgetWatcher(mgr, budgetKV)
	bus := &controller.BusReconciler{Client: mgr.GetClient(), Bus: busManager, Pool: natsPool, States: busStates}
	netPol := newNetPolicySync(mgr)
	toolAuthz := mustToolAuthz(f.toolAuthz)

	// The install CA that signs the serving certificates of the services that carry tokens.
	installCA := mustAddInstallCA(mgr)
	// Signs the discussion gateways' certificates; nil when the install serves them plain. The
	// network policies admit the gateways' TLS port exactly when it is set.
	gatewayTLS := controller.GatewayTLSFromEnv(installCA, os.Getenv)
	mustAddBrokerCertificate(mgr, installCA)
	netPol.Config.GatewayTLS = gatewayTLS != nil

	// KubemootConfig controller is listed first to populate the cache before others start.
	// Registration order is preserved from the original setup sequence.
	// One pull tracker serves every controller that downloads models, so a tag that
	// a Model and an EmbeddingModel both name is downloaded once.
	modelPulls := &controller.PullTracker{}
	vectorStores := &controller.VectorStores{Client: mgr.GetClient(), Config: configCache, Admin: vectorstore.PGAdmin{}}
	// The ModelServer reconciler is shared with the model lifecycle server, which
	// publishes the server state after a model wakes or sleeps.
	modelServers := &controller.ModelServerReconciler{
		Client: mgr.GetClient(), Scheme: mgr.GetScheme(), ConfigCache: configCache, NATSPublisher: natsPublisher,
		Pulls: modelPulls,
		Calibration: controller.MCPCalibrator{
			Client: mgr.GetClient(), Publisher: natsPublisher, Version: buildVersion(),
		},
		CalibrationMemory: natsPublisher.CalibrationStore(),
		Drift:             driftWatch(mgr.GetClient(), natsPublisher),
	}
	recruitIntake := mustAddRecruitIntake(mgr, natsPool)
	mustSetupControllers(mgr, []controllerSetup{
		{"KubemootConfig", (&controller.KubemootConfigReconciler{
			Client: mgr.GetClient(), Scheme: mgr.GetScheme(), ConfigCache: configCache,
			Release: os.Getenv(controller.ReleaseEnv), CalibrationMemory: natsPublisher.CalibrationStore(),
		}).SetupWithManager},
		{"ModelServer", modelServers.SetupWithManager},
		{"Model", (&controller.ModelReconciler{
			Client: mgr.GetClient(), APIReader: mgr.GetAPIReader(), Scheme: mgr.GetScheme(), Pulls: modelPulls,
			Recorder: mgr.GetEventRecorder("model-controller"),
		}).SetupWithManager},
		{"MCPServer", (&controller.MCPServerReconciler{
			Client: mgr.GetClient(), Scheme: mgr.GetScheme(), ConfigCache: configCache, NATSPublisher: natsPublisher,
			NetPol: netPol, ToolAuthz: toolAuthz, Recorder: mgr.GetEventRecorder("mcpserver-controller"),
		}).SetupWithManager},
		{"EmbeddingModel", (&controller.EmbeddingModelReconciler{
			Client: mgr.GetClient(), Scheme: mgr.GetScheme(), Pulls: modelPulls, Fingerprints: vectorStores,
			ConfigCache: configCache,
		}).SetupWithManager},
		{"RAGSource", (&controller.RAGSourceReconciler{
			Client: mgr.GetClient(), Scheme: mgr.GetScheme(), ConfigCache: configCache,
			HTTPClient:   &http.Client{Timeout: 10 * time.Second},
			VectorStores: vectorStores, Fingerprints: vectorStores,
			ExternalEngines: &retrievalcheck.Checker{HTTPClient: &http.Client{Timeout: 30 * time.Second}},
			Rerank:          controller.RerankGateFromEnv(os.Getenv),
		}).SetupWithManager},
		{"VectorStoreCleanup", (&controller.VectorStoreCleanupReconciler{
			Client: mgr.GetClient(), Stores: vectorStores,
		}).SetupWithManager},
		{"Agent", (&controller.AgentReconciler{
			Client: mgr.GetClient(), ConfigCache: configCache, NATS: natsPool, NetPol: netPol, ToolAuthz: toolAuthz,
			MemoryStore: mootStore[controller.StoreEndpoint](), Recorder: mgr.GetEventRecorder("agent-controller"),
		}).SetupWithManager},
		{"Skill", (&controller.SkillReconciler{
			Client: mgr.GetClient(), Scheme: mgr.GetScheme(), NATSPublisher: natsPublisher,
		}).SetupWithManager},
		{"CrewSchedulingPolicy", (&controller.CrewSchedulingPolicyReconciler{
			Client: mgr.GetClient(),
		}).SetupWithManager},
		{"MootArchetype", (&controller.MootArchetypeReconciler{
			Client: mgr.GetClient(),
		}).SetupWithManager},
		{"CrewArchetype", (&controller.CrewArchetypeReconciler{
			Client: mgr.GetClient(),
		}).SetupWithManager},
		{"Moot", (&controller.MootReconciler{
			Client: mgr.GetClient(), Scheme: mgr.GetScheme(), ConfigCache: configCache,
			Recorder: mgr.GetEventRecorder("moot-controller"), NetPol: netPol, GatewayTLS: gatewayTLS,
			RegisteredAccounts: controller.RegisteredAccountsFromEnv(os.Getenv),
			AccountBrokerURL:   os.Getenv(controller.AccountBrokerURLEnv),
			AskerPolicyHosts:   askerPolicyHosts(),
			Bus:                busStates,
			MemoryStore:        mootStore[controller.StoreEndpoint](),
			Store:              mootStoreConfig(),
			Data:               mootDataRemover(mgr.GetClient(), busManager, natsPool),
			Meter:              budgetKV,
			MeterChanged:       budgetEvents,
		}).SetupWithManager},
		{"Bus", bus.SetupWithManager},
		{"BusCluster", (&controller.ClusterBusReconciler{
			Client: mgr.GetClient(), Namespace: controller.OperatorNamespace(), Bus: bus,
		}).SetupWithManager},
		{"BusAccess", (&controller.BusAccessReconciler{
			Client: mgr.GetClient(), Bus: busManager, OperatorNamespace: controller.OperatorNamespace(),
			Recorder: mgr.GetEventRecorder("busaccess-controller"),
		}).SetupWithManager},
		{"MCPGateway", (&controller.MCPGatewayReconciler{
			Client: mgr.GetClient(), APIReader: mgr.GetAPIReader(), Scheme: mgr.GetScheme(),
			ConfigCache: configCache, NATSPublisher: natsPublisher, NetPol: netPol, ToolAuthz: toolAuthz,
			Recorder: mgr.GetEventRecorder("mcpgateway-controller"),
		}).SetupWithManager},
		{"Crew", (&controller.CrewReconciler{
			Client: mgr.GetClient(), Scheme: mgr.GetScheme(), ConfigCache: configCache, NATS: natsPool,
			Accounts: accountStorage(busManager), Recorder: mgr.GetEventRecorder("crew-controller"), NetPol: netPol,
			MemoryStore: mootStore[controller.CrewRetirement](), Ledger: mootStore[controller.CrewLedger](),
			Lifecycle: controller.LifecycleSettings{DefaultIdleWindow: f.idleWindow, WriteupSafetyWindow: f.writeupWindow,
				MaxThreadAge: f.maxThreadAge},
			Activity: crewCaughtUp,
		}).SetupWithManager},
		{"RecruitIntake", (&recruitintake.Reconciler{
			Client: mgr.GetClient(),
			Intake: recruitIntake,
		}).SetupWithManager},
		{"Recruitment", (&controller.RecruitmentReconciler{
			Client: mgr.GetClient(), Ledger: mootStore[controller.CrewLedger](),
			StatusPublisherIn: controller.StatusPublishers(natsPool),
		}).SetupWithManager},
		{"MCPCatalog", (&controller.MCPCatalogReconciler{
			Client: mgr.GetClient(), Scheme: mgr.GetScheme(),
			Recorder: mgr.GetEventRecorder("mcpcatalog-controller"),
		}).SetupWithManager},
		{"MCPServerReport", (&controller.MCPServerReportReconciler{
			Client: mgr.GetClient(), Scheme: mgr.GetScheme(), NATSPublisher: natsPublisher,
		}).SetupWithManager},
		{"CrewFitness", (&controller.CrewFitnessReconciler{
			Client: mgr.GetClient(), APIReader: mgr.GetAPIReader(), RESTConfig: mgr.GetConfig(), Scheme: mgr.GetScheme(),
			SandboxReadRoles: splitRoles(f.sandboxReadRoles), ConfigCache: configCache,
			MemoryStore: mootStore[controller.MemoryPurger](),
		}).SetupWithManager},
		{"CrewFitnessSuite", (&controller.CrewFitnessSuiteReconciler{
			Client: mgr.GetClient(), APIReader: mgr.GetAPIReader(), Scheme: mgr.GetScheme(), NATS: natsPool,
			OperatorVersion: buildVersion(), ConfigCache: configCache, MemoryStore: mootStore[controller.MemoryPurger](),
			GeneralQuestions: generalquestions.Scenarios(),
		}).SetupWithManager},
		{"NotificationSink", (&controller.NotificationSinkReconciler{
			Client: mgr.GetClient(), Scheme: mgr.GetScheme(),
		}).SetupWithManager},
		{"Namespace", (&controller.NamespaceReconciler{
			Client: mgr.GetClient(), ConfigCache: configCache, NetPol: netPol, APIReader: mgr.GetAPIReader(),
		}).SetupWithManager},
	})
	// +kubebuilder:scaffold:builder

	f.reports.http2 = f.enableHTTP2
	mustAddRunnables(mgr, natsPool, busManager, f.reports, installCA, crewCaughtUp)
	mustAddModelLifecycleServer(mgr, natsPublisher, modelServers)

	// Register validating webhooks
	if len(f.webhookCertPath) > 0 {
		mustSetupWebhooks(mgr)
	}

	mustAddCertWatcher(mgr, metricsCertWatcher, "metrics")
	mustAddCertWatcher(mgr, webhookCertWatcher, "webhook")

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up ready check")
		os.Exit(1)
	}

	setupLog.Info("starting manager", "webhooks", len(f.webhookCertPath) > 0)
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		setupLog.Error(err, "problem running manager")
		os.Exit(1)
	}
}

// askerPolicyHosts is the policy decision point hosts the install trusts for crews' external
// askers rules. An entry that is not a plain host name is logged and never trusted.
func askerPolicyHosts() identity.PolicyHosts {
	hosts, rejected := controller.AskerPolicyHostsFromEnv(os.Getenv)
	if len(rejected) > 0 {
		setupLog.Info("Ignoring asker policy host entries that are not a plain host name",
			"setting", controller.AskerPolicyHostsEnv, "entries", rejected)
	}
	return hosts
}

// newNetPolicySync reads the network policy setting from the environment and returns the
// applier every controller shares. With the flag off it still removes the policies the
// operator generated earlier, and creates none.
func newNetPolicySync(mgr ctrl.Manager) *controller.NetPolicySync {
	cfg, warnings := netpol.ConfigFromEnv(os.Getenv)
	for _, w := range warnings {
		setupLog.Info("network policy setting ignored", "reason", w)
	}
	setupLog.Info("network policies", "enabled", cfg.Enabled, "ingress", cfg.Ingress,
		"egress", string(cfg.Egress), "cilium", string(cfg.Cilium))
	return &controller.NetPolicySync{
		Client: mgr.GetClient(), Scheme: mgr.GetScheme(), Config: cfg,
		CiliumInstalled: controller.CiliumKindInstalled(mgr.GetRESTMapper()),
	}
}

// buildVersion is the operator's module version from its build info; "dev" when
// the build carries none.
func buildVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

// driftWatch watches calibrated servers for drift and asks the scheduling crew
// named by KUBEMOOT_SCHEDULING_CREW (namespace/name) to judge it; nil when that is
// unset or malformed.
func driftWatch(c ctrlclient.Reader, publisher *kubemootnats.Publisher) controller.DriftWatch {
	raw := os.Getenv(controller.SchedulingCrewEnv)
	crew, ok := controller.ParseCrewRef(raw)
	if !ok {
		if raw != "" {
			setupLog.Info("ignoring malformed scheduling crew", "env", controller.SchedulingCrewEnv, "value", raw)
		}
		return nil
	}
	return controller.NATSDriftWatch{Client: c, KV: publisher, Crew: crew, Now: time.Now}
}

// mootStore finds the Moot store of a namespace as the part of the operator T takes it. Every Moot has a
// store of its own in its namespace, so the address follows from the namespace and the operator presents
// its projected token to each.
func mootStore[T any]() controller.StoreOf[T] {
	if os.Getenv(controller.EnvMootStoreImage) == "" {
		return nil // an install that names no store image runs none: nothing is wired to an address that is not there
	}
	tokenFile := os.Getenv(mootstore.EnvTokenFile)
	if tokenFile == "" {
		tokenFile = mootstore.DefaultTokenFile
	}
	return func(namespace string) T {
		c := mootstore.New(controller.MootStoreURL(namespace), namespace, tokenFile)
		t, _ := any(c).(T)
		return t
	}
}

// mootStoreConfig reads what every Moot's store is built from. An install with no store image runs no
// store, and a setting that cannot be read stops the operator at start: a store built from a half-read
// setting would run with the wrong rules.
func mootStoreConfig() *controller.MootStoreConfig {
	cfg, err := controller.MootStoreConfigFromEnv(os.Getenv)
	if err != nil {
		setupLog.Error(err, "unable to read the Moot store settings")
		os.Exit(1)
	}
	return cfg
}

// accountStorage is how a crew's deletion learns that its account never had storage; nil with no bus manager.
func accountStorage(bus *busacct.Manager) controller.AccountStorage {
	if bus == nil {
		return nil
	}
	return bus
}

// mootDataRemover is what a deleted Moot's data is deleted with: its NATS streams, buckets and account.
// With no bus manager nothing lives outside the namespace to delete.
func mootDataRemover(c ctrlclient.Client, bus *busacct.Manager, pool *kubemootnats.Pool) controller.MootDataRemover {
	if bus == nil {
		return nil
	}
	return &controller.NATSDataRemover{Pool: pool, Bus: bus, Client: c}
}

// splitRoles reads a comma-separated list of role names, dropping blanks.
func splitRoles(list string) []string {
	var out []string
	for _, r := range strings.Split(list, ",") {
		if r = strings.TrimSpace(r); r != "" {
			out = append(out, r)
		}
	}
	return out
}
