package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/littlejo/pulumi-cilium/sdk/go/cilium"
	"github.com/ovh/pulumi-ovh/sdk/v2/go/ovh/dedicated"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi/config"
	"github.com/pulumiverse/pulumi-talos/sdk/go/talos/client"
	"github.com/pulumiverse/pulumi-talos/sdk/go/talos/cluster"
	"github.com/pulumiverse/pulumi-talos/sdk/go/talos/imagefactory"
	"github.com/pulumiverse/pulumi-talos/sdk/go/talos/machine"
	"gopkg.in/yaml.v3"

	"github.com/pulumi/pulumi-local/sdk/go/local"
)

// The two in-cluster hosts a node has to reach over TLS -- the registry it
// pulls images from, and the OIDC issuer the apiserver validates tokens
// against -- and the local file holding the CA bundle that signs both. The
// bundle is written by `task vault:ca-bundle`, read straight out of Vault's
// pki and pki_int mounts, and is gitignored: it is per-cluster material,
// regenerated rather than committed. The path is relative to this project's
// directory, which is where the pulumi task runs.
const (
	registryHost = "registry.pkg.weebo.poc"
	authHost     = "dex.weebo.poc"
	// The admin issuer's host (Authentik itself, not dex), resolved the same
	// way as authHost: the apiserver fetches its discovery document and JWKS.
	adminAuthHost   = "auth.weebo.poc"
	s3Host          = "s3-main.weebo.poc"
	clusterCABundle = "../.tmp/weebo-si-ca.pem"
)

// The admin issuer: Authentik's `kube-admin` application (2.argo/helm/auth/sub,
// applications.kube-admin), whose authorization flow demands a second factor
// (admin-step-up). Pinned here rather than read from Vault like the dex
// issuer: slug and client id are in git on both sides, and change together.
const (
	adminIssuerURL = "https://" + adminAuthHost + "/application/o/kube-admin/"
	adminClientID  = "kube-admin"
)

// The apiserver's structured authentication config: two JWT authenticators,
// both validated against caPEM.
//
//   - jwt[0], dev: the dex issuer and client given here. Usernames
//     `labsso:` + email, groups `labsso:` + name -- MINUS weebo_admin. That
//     path is the everyday kubectl context and the token Che's dashboard hands
//     the apiserver; neither is cluster-admin any more.
//   - jwt[1], admin: Authentik's kube-admin application (adminIssuerURL),
//     reached only through the admin-step-up flow, so behind a second factor,
//     with one-hour tokens and no refresh. Usernames `labsso-admin:` + email,
//     all groups, so labsso:weebo_admin -> weebo-admin-crb (cluster-admin).
//     The distinct prefix lets the apiserver audit tell the two identities
//     apart, and no RoleBinding of a dev-ws-* namespace names this one.
//
// Built as an object and handed to the YAML marshaller rather than printed
// into a text template: certificateAuthority carries a whole PEM bundle, and
// in a template that PEM has to be escaped by hand into a double-quoted scalar
// -- correct only as long as newlines are the sole character that scalar
// treats specially, and silently corrupt otherwise. The marshaller picks a
// scalar style that fits whatever it is given.
func authenticationConfig(issuerURL, clientID, caPEM string) (string, error) {
	claimValidationRules := []map[string]interface{}{
		{
			"expression": "claims.email_verified == true",
			"message":    "email must be verified",
		},
	}
	userValidationRules := []map[string]interface{}{
		{
			"expression": "!user.username.startsWith('system:')",
			"message":    "username cannot used reserved system: prefix",
		},
		{
			"expression": "user.groups.all(group, !group.startsWith('system:'))",
			"message":    "groups cannot used reserved system: prefix",
		},
	}
	issuer := func(url, audience string) map[string]interface{} {
		return map[string]interface{}{
			"url":                  url,
			"audiences":            []string{audience},
			"audienceMatchPolicy":  "MatchAny",
			"certificateAuthority": caPEM,
		}
	}

	doc, err := yaml.Marshal(map[string]interface{}{
		"apiVersion": "apiserver.config.k8s.io/v1beta1",
		"kind":       "AuthenticationConfiguration",
		"jwt": []map[string]interface{}{
			{
				"issuer":               issuer(issuerURL, clientID),
				"claimValidationRules": claimValidationRules,
				"claimMappings": map[string]interface{}{
					// The prefix keeps every OIDC identity in its own namespace, so
					// no token can name a subject an in-cluster binding already uses.
					"username": map[string]interface{}{
						"expression": `"labsso:" + claims.email`,
					},
					// weebo_admin is dropped: cluster-admin is only reachable
					// through jwt[1]. `has()` so a token without a groups claim
					// maps to no groups instead of failing the expression.
					"groups": map[string]interface{}{
						"expression": `has(claims.groups) ? dyn(claims.groups).filter(g, g != "weebo_admin").map(g, "labsso:" + g) : []`,
					},
					"uid": map[string]interface{}{
						"expression": "claims.sub",
					},
				},
				"userValidationRules": userValidationRules,
			},
			{
				"issuer":               issuer(adminIssuerURL, adminClientID),
				"claimValidationRules": claimValidationRules,
				"claimMappings": map[string]interface{}{
					"username": map[string]interface{}{
						"expression": `"labsso-admin:" + claims.email`,
					},
					"groups": map[string]interface{}{
						"claim":  "groups",
						"prefix": "labsso:",
					},
					"uid": map[string]interface{}{
						"expression": "claims.sub",
					},
				},
				"userValidationRules": userValidationRules,
			},
		},
	})
	if err != nil {
		return "", fmt.Errorf("failed to marshal the apiserver authentication config: %w", err)
	}
	return string(doc), nil
}

func main() {
	pulumi.Run(func(ctx *pulumi.Context) error {
		conf := config.New(ctx, "")
		talosVersion := conf.Require("talosVersion")
		talosInstallVersion := conf.Get("talosInstallVersion")
		kubeVersion := conf.Get("kubeVersion")
		ciliumVersion := conf.Get("ciliumVersion")
		authEnabled := conf.GetBool("authEnabled")
		platform := "metal"
		nodeName := "weebo4"

		// Prepare Talos

		tmpYamlSchema, err := yaml.Marshal(map[string]interface{}{
			"customization": map[string]interface{}{
				"extraKernelArgs": []string{
					"net.ifnames=0",
				},
				"systemExtensions": map[string]interface{}{
					"officialExtensions": []string{
						"siderolabs/iscsi-tools",
						"siderolabs/util-linux-tools",
						"siderolabs/intel-ucode",
						"siderolabs/mei",
						"siderolabs/youki",
						"siderolabs/crun",
						"siderolabs/wasmedge",
						"siderolabs/fuse3",
					},
				},
			},
		})
		if err != nil {
			return err
		}

		schema, err := imagefactory.NewSchematic(ctx, "schematicResource", &imagefactory.SchematicArgs{
			Schematic: pulumi.String(tmpYamlSchema),
		})
		if err != nil {
			return err
		}

		schematicID := schema.ID().ApplyT(func(s pulumi.ID) (string, error) {
			return string(s), nil
		}).(pulumi.StringOutput)

		ctx.Export("schematicId", schematicID)

		// Update Schema

		tmpUpdateYamlSchema, err := yaml.Marshal(map[string]interface{}{
			"customization": map[string]interface{}{
				"extraKernelArgs": []string{
					"net.ifnames=0",
				},
				"systemExtensions": map[string]interface{}{
					"officialExtensions": []string{
						"siderolabs/iscsi-tools",
						"siderolabs/util-linux-tools",
						"siderolabs/intel-ucode",
						"siderolabs/mei",
						"siderolabs/youki",
						"siderolabs/crun",
						"siderolabs/wasmedge",
						"siderolabs/fuse3",
						// Runs the ExtensionServiceConfig "netbird" below; the node's
						// VPN peer, and the apid/apiserver fallback in the firewall.
						"siderolabs/netbird",
					},
				},
			},
		})
		if err != nil {
			return err
		}

		schemaUpdate, err := imagefactory.NewSchematic(ctx, "schematicUpdateResource", &imagefactory.SchematicArgs{
			Schematic: pulumi.String(tmpUpdateYamlSchema),
		})
		if err != nil {
			return err
		}

		schematicUpdateID := schemaUpdate.ID().ApplyT(func(s pulumi.ID) (string, error) {
			return string(s), nil
		}).(pulumi.StringOutput)

		ctx.Export("schematicUpdateId", schematicUpdateID)

		urlUpdateResult := imagefactory.GetUrlsOutput(ctx, imagefactory.GetUrlsOutputArgs{
			Platform:     pulumi.StringPtr(platform),
			TalosVersion: pulumi.String(talosVersion),
			SchematicId:  schematicUpdateID.ToStringOutput(),
		})

		urlResult := imagefactory.GetUrlsOutput(ctx, imagefactory.GetUrlsOutputArgs{
			Platform:     pulumi.StringPtr(platform),
			TalosVersion: pulumi.String(talosInstallVersion),
			SchematicId:  schematicID.ToStringOutput(),
		})

		qcow2Url := urlResult.SchematicId().ApplyT(func(schematicId string) (string, error) {
			return fmt.Sprintf("https://factory.talos.dev/image/%s/%s/%s-amd64.qcow2", schematicId, talosInstallVersion, platform), nil
		}).(pulumi.StringOutput)

		ctx.Export("imageUrl", urlResult.ToGetUrlsResultOutput().Urls().Installer())
		ctx.Export("updateImageUrl", urlUpdateResult.ToGetUrlsResultOutput().Urls().Installer())
		ctx.Export("qcow2Url", qcow2Url)

		// Prepare OVH
		serviceName := os.Getenv("SERVER_NAME")
		if serviceName == "" {
			return fmt.Errorf("SERVER_NAME environment variable is not set")
		}
		dnsName := os.Getenv("DNS_NAME")
		if dnsName == "" {
			return fmt.Errorf("DNS_NAME environment variable is not set")
		}
		dnsAltName := os.Getenv("DNS_ALT_NAME")
		if dnsAltName == "" {
			return fmt.Errorf("DNS_ALT_NAME environment variable is not set")
		}

		// Reinstall the server with Talos
		reinstall, err := dedicated.NewServerReinstallTask(ctx, "reinstallTalos", &dedicated.ServerReinstallTaskArgs{
			ServiceName: pulumi.String(serviceName),
			Os:          pulumi.String("byoi_64"),
			Customizations: &dedicated.ServerReinstallTaskCustomizationsArgs{
				Hostname:          pulumi.String(nodeName),
				ImageType:         pulumi.String("qcow2"),
				ImageUrl:          qcow2Url,
				EfiBootloaderPath: pulumi.String("\\EFI\\BOOT\\BOOTX64.EFI"),
			},
		},
			// A replace of this task wipes the disk of the only node. The image URL
			// embeds the Image Factory schematic ID, which the factory re-derived for
			// unchanged content in Nov 2026, so a `refresh` alone produced a replace.
			// Inputs are frozen after the first install, and Protect fails any
			// delete/replace that still gets through. Deliberate reinstall:
			// `pulumi state unprotect <urn>`, then `pulumi up --replace <urn>`.
			pulumi.IgnoreChanges([]string{"serviceName", "os", "customizations"}),
			pulumi.Protect(true),
		)
		if err != nil {
			return err
		}

		serverNetwork, err := dedicated.GetServerSpecificationsNetwork(ctx, &dedicated.GetServerSpecificationsNetworkArgs{
			ServiceName: serviceName,
		}, nil)
		if err != nil {
			return err
		}

		// The cluster's PKI and tokens: replaced, every certificate and
		// kubeconfig in use is void. Protected so only a deliberate
		// `pulumi state unprotect` can let that happen.
		secrets, err := machine.NewSecrets(ctx, "secrets", nil, pulumi.Protect(true))
		if err != nil {
			return err
		}

		configuration := machine.GetConfigurationOutput(ctx, machine.GetConfigurationOutputArgs{
			ClusterName:       pulumi.String(fmt.Sprintf("%s-cluster", nodeName)),
			MachineType:       pulumi.String("controlplane"),
			ClusterEndpoint:   pulumi.String(fmt.Sprintf("https://%s:6443", serverNetwork.Routing.Ipv4.Ip)),
			MachineSecrets:    secrets.MachineSecrets,
			TalosVersion:      pulumi.String(talosVersion),
			KubernetesVersion: pulumi.StringPtr(kubeVersion),
		})

		talosConfig := client.GetConfigurationOutput(ctx, client.GetConfigurationOutputArgs{
			ClusterName: configuration.ClusterName(),
			ClientConfiguration: client.GetConfigurationClientConfigurationArgs{
				CaCertificate:     secrets.ClientConfiguration.CaCertificate(),
				ClientCertificate: secrets.ClientConfiguration.ClientCertificate(),
				ClientKey:         secrets.ClientConfiguration.ClientKey(),
			},
			Nodes: pulumi.StringArray{
				pulumi.String(serverNetwork.Routing.Ipv4.Ip),
			},
			Endpoints: pulumi.StringArray{
				pulumi.String(serverNetwork.Routing.Ipv4.Ip),
			},
		}, nil)

		_, err = local.NewFile(ctx, "talosconfig", &local.FileArgs{
			Content:  talosConfig.TalosConfig(),
			Filename: pulumi.String("../0.config/talosconfig2.yaml"),
		})
		if err != nil {
			return err
		}

		ctx.Export("clusterName", configuration.ClusterName())
		ctx.Export("clusterEndpoint", configuration.ClusterEndpoint())
		ctx.Export("MasterIPv4", pulumi.String(serverNetwork.Routing.Ipv4.Ip))
		ctx.Export("MasterIPv6", pulumi.String(serverNetwork.Routing.Ipv6.Ip))

		// Longhorn disk layout, published to longhorn-manager through a node
		// annotation instead of the chart's single defaultDataPath, because the
		// node carries two SSDs and Longhorn must schedule on both:
		//   - /var/mnt/staticdisk is the "staticdisk" user volume on sdb, dedicated
		//     to Longhorn. Longhorn's own 30% default targets its stock
		//     /var/lib/longhorn path, where the reserve shields the OS; nothing
		//     else writes to sdb, so 10% is enough to absorb snapshot growth and
		//     the transient second copy a rebuild needs. Over-provisioning is
		//     already capped at 100% and scheduling still stops below
		//     storageMinimalAvailablePercentage of real free space.
		//   - /var/lib/longhorn lives on the EPHEMERAL partition of the boot SSD
		//     (sda), the same filesystem as /var, the container image store, the
		//     logs and every local-path PVC. The reservation is deliberately larger
		//     than 30%: whatever Longhorn allocates there is invisible to kubelet's
		//     eviction thresholds, so filling that disk takes the node down, not
		//     just the volume.
		longhornDisks, err := json.Marshal([]map[string]interface{}{
			{
				"path":            "/var/mnt/staticdisk",
				"allowScheduling": true,
				"storageReserved": 47986761728, // 10% of 480 GB
				"tags":            []string{"static"},
			},
			{
				"path":            "/var/lib/longhorn",
				"allowScheduling": true,
				"storageReserved": 200000000000, // ~42% of 476 GB, shared with the OS
				"tags":            []string{"system"},
			},
		})
		if err != nil {
			return fmt.Errorf("failed to marshal longhorn disks config: %w", err)
		}

		podSubnets := []string{"10.245.0.0/16", "fd00:10:245::/56"}

		jsonPatchConfig := urlUpdateResult.Urls().Installer().ApplyT(func(installerUrl string) (string, error) {
			conf := map[string]interface{}{
				"cluster": map[string]interface{}{
					"allowSchedulingOnControlPlanes": true,
					"extraManifests": []string{
						"https://github.com/kubernetes-sigs/metrics-server/releases/latest/download/components.yaml",
						"https://raw.githubusercontent.com/alex1989hu/kubelet-serving-cert-approver/main/deploy/standalone-install.yaml",
					},
					"network": map[string]interface{}{
						"cni": map[string]interface{}{
							"name": "none",
						},
						"podSubnets": podSubnets,
						"serviceSubnets": []string{
							"10.128.0.0/12",
							"fd00:10:128::/112",
						},
						// "controllerManager": map[string]interface{}{
						// 	"extraArgs": map[string]interface{}{
						// 		"node-cidr-mask-size-ipv4": "24",
						// 		"node-cidr-mask-size-ipv6": "112",
						// 		"controllers":              "*,tokencleaner,-node-ipam-controller",
						// 	},
						// },
					},
					"proxy": map[string]interface{}{
						"disabled": true,
					},
					// Plain-HTTP /metrics for otel-controlplane (2.argo/helm/monitoring),
					// which runs on the host network. Loopback only: this node has no
					// host firewall, so 0.0.0.0 would publish it on the internet, and
					// the client port's /metrics needs an etcd client cert, i.e. full
					// read/write on etcd. Talos 1.14 keeps a customised value instead
					// of moving metrics to its new mTLS listener on 2383.
					// Changing it restarts etcd, so the API blinks on `pulumi up`.
					"etcd": map[string]interface{}{
						"extraArgs": map[string]interface{}{
							"listen-metrics-urls": "http://127.0.0.1:2381",
						},
					},
					"apiServer": map[string]interface{}{
						"certSANs": []string{
							serverNetwork.Routing.Ipv4.Ip,
							strings.ReplaceAll(serverNetwork.Routing.Ipv6.Ip, "/128", ""),
							dnsName,
							dnsAltName,
						},
						// A soft cap on the Go heap, not a container limit. At the
						// default GOGC=100 the apiserver lets its heap roughly double
						// before collecting, and nothing here pushed back: the static
						// pod carries requests.memory 512Mi, no limit, no GOMEMLIMIT
						// and no GOGC. Measured 2026-09-05 at 2492 MiB RSS against
						// 1116 MiB of live heap (go_memstats_heap_alloc) -- so roughly
						// 1.4 GiB was GC headroom and idle spans rather than data,
						// including 231 MiB of buck_hash_sys allocation-profiling
						// metadata.
						//
						// GOMEMLIMIT makes Go collect harder as it approaches the
						// number instead of exceeding it. It cannot OOMKill the
						// control plane the way resources.limits.memory could, which
						// is why it is the knob to reach for on a single-node cluster
						// where the apiserver dying takes everything with it. Trading
						// a little more GC CPU (median cycle was 0.14 ms, and this
						// node runs at 15% of 12 cores) for ~700 MiB of RSS.
						//
						// Raise it if apiserver CPU climbs noticeably or
						// go_gc_duration_seconds worsens -- the value is a ceiling to
						// tune, not a fact. Talos has --profiling=false, so pprof
						// cannot attribute the heap; the Go memstats in
						// `kubectl get --raw /metrics` are the only handle.
						//
						// It did climb. Once the 2026-10-24 bumps brought the cluster
						// to 202 CRDs, live heap reached ~1.15 GiB, with ~0.7 GiB of
						// non-heap overhead on top (fragmentation, ~10k goroutine
						// stacks). Go then held the heap goal at the live heap and
						// collected 5 times a second: GC took nearly all of the ~9
						// cores the apiserver burned, against ~1.7 for real work
						// (go_cpu_classes_*_cpu_seconds_total, 2026-10-25). 4000MiB is now only a backstop above the
						// ~2.5-3 GiB the process reaches unconstrained, and the node
						// has ~60 GiB. Anything under ~3 GiB thrashes again.
						"env": map[string]interface{}{
							"GOMEMLIMIT": "4000MiB",
						},
						"extraArgs": map[string]interface{}{
							"feature-gates": "UserNamespacesSupport=true",
						},
					},
				},
				"machine": map[string]interface{}{
					"sysctls": map[string]interface{}{
						"net.ipv4.ip_forward":          1,
						"net.ipv6.conf.all.forwarding": 1,
						"vm.nr_hugepages":              2048,
						"net.ipv6.conf.all.autoconf":   0,
						"net.ipv6.conf.all.accept_ra":  0,
						// 0, not 1: with Cilium's legacy host routing, a pod's DNS
						// query redirected to the transparent DNS proxy carries the
						// 0x200 fwmark, and with src_valid_mark=1 the kernel's source
						// check follows that mark into table 2004 (`local default dev
						// lo`) and rejects the packet. Every IPv4 lookup from a pod
						// under a `rules.dns` policy (all toFQDNs, so networkProfiles)
						// then timed out, IPv6 being unaffected. Verified on this node
						// by flipping it live. cilium/cilium#46284, #46260.
						"net.ipv4.conf.all.src_valid_mark": 0,
						"user.max_user_namespaces":         11255,
					},
					"kubelet": map[string]interface{}{
						"extraArgs": map[string]interface{}{
							"rotate-server-certificates": true,
							// Lets the kubelet pull from registry.pkg.weebo.poc with
							// the service-account token of the pod it is starting,
							// instead of an imagePullSecret shared by everything.
							// The plugin these two name is installed by the
							// angos-credential-provider-installer DaemonSet
							// (2.argo/helm/angos).
							//
							// BOTH PATHS MUST ALREADY EXIST ON EVERY NODE. A kubelet
							// whose config file or plugin binary is missing does not
							// degrade, it refuses to start -- and here that node is
							// also the control plane. Check before applying:
							//   task t -- -n <node> list /var/lib/kubelet/credential-providers
							//
							// Not `machine.kubelet.credentialProviderConfig`, which
							// would write the config for us but pins the bin dir to
							// /usr/local/lib/kubelet/credentialproviders, a path only
							// a Talos system extension can fill. /var carries no
							// noexec here, so the plugin runs from the kubelet's own
							// directory and no custom image or reboot is involved.
							"image-credential-provider-config":  "/var/lib/kubelet/credential-providers/config.yaml",
							"image-credential-provider-bin-dir": "/var/lib/kubelet/credential-providers",
						},
						"extraMounts": []map[string]interface{}{
							{
								"source":      "/var/local-path-provisioner",
								"destination": "/var/local-path-provisioner",
								"type":        "bind",
								"options":     []string{"bind", "rshared", "rw"},
							},
						},
						"extraConfig": map[string]interface{}{
							"featureGates": map[string]interface{}{
								"UserNamespacesSupport": true,
							},
							// Default 110 was full (one pod per sidecar per
							// workspace). Ceiling: the node's /24 podCIDR (254
							// IPs, ipam kubernetes) minus Cilium's router and
							// health addresses.
							"maxPods": 250,
						},
					},
					"seccompProfiles": []map[string]interface{}{
						{
							"name": "ci-build.json",
							"value": map[string]interface{}{
								"defaultAction": "SCMP_ACT_ERRNO",
								"architectures": []string{
									"SCMP_ARCH_X86_64",
									"SCMP_ARCH_X86",
									"SCMP_ARCH_X32",
								},
								"syscalls": []map[string]interface{}{
									{
										"action": "SCMP_ACT_ALLOW",
										"names": []string{
											"_llseek",
											"_newselect",
											"accept",
											"accept4",
											"access",
											"alarm",
											"arch_prctl",
											"bind",
											"brk",
											"capget",
											"capset",
											"chdir",
											"chmod",
											"chown",
											"chown32",
											"chroot",
											"clock_getres",
											"clock_getres_time64",
											"clock_gettime",
											"clock_gettime64",
											"clock_nanosleep",
											"clock_nanosleep_time64",
											"clone",
											"clone3",
											"close",
											"close_range",
											"connect",
											"copy_file_range",
											"creat",
											"dup",
											"dup2",
											"dup3",
											"epoll_create",
											"epoll_create1",
											"epoll_ctl",
											"epoll_ctl_old",
											"epoll_pwait",
											"epoll_pwait2",
											"epoll_wait",
											"epoll_wait_old",
											"eventfd",
											"eventfd2",
											"execve",
											"execveat",
											"exit",
											"exit_group",
											"faccessat",
											"faccessat2",
											"fadvise64",
											"fadvise64_64",
											"fallocate",
											"fchdir",
											"fchmod",
											"fchmodat",
											"fchmodat2",
											"fchown",
											"fchown32",
											"fchownat",
											"fcntl",
											"fcntl64",
											"fdatasync",
											"fgetxattr",
											"flistxattr",
											"flock",
											"fork",
											"fremovexattr",
											"fsetxattr",
											"fstat",
											"fstat64",
											"fstatat64",
											"fstatfs",
											"fstatfs64",
											"fsync",
											"ftruncate",
											"ftruncate64",
											"futex",
											"futex_time64",
											"futimesat",
											"get_mempolicy",
											"get_robust_list",
											"getcpu",
											"getcwd",
											"getdents",
											"getdents64",
											"getegid",
											"getegid32",
											"geteuid",
											"geteuid32",
											"getgid",
											"getgid32",
											"getgroups",
											"getgroups32",
											"getitimer",
											"getpeername",
											"getpgid",
											"getpgrp",
											"getpid",
											"getppid",
											"getpriority",
											"getrandom",
											"getresgid",
											"getresgid32",
											"getresuid",
											"getresuid32",
											"getrlimit",
											"getrusage",
											"getsid",
											"getsockname",
											"getsockopt",
											"gettid",
											"gettimeofday",
											"getuid",
											"getuid32",
											"getxattr",
											"inotify_add_watch",
											"inotify_init",
											"inotify_init1",
											"inotify_rm_watch",
											"io_cancel",
											"io_destroy",
											"io_getevents",
											"io_pgetevents",
											"io_pgetevents_time64",
											"io_setup",
											"io_submit",
											"ioctl",
											"ioprio_get",
											"kill",
											"landlock_add_rule",
											"landlock_create_ruleset",
											"landlock_restrict_self",
											"lchown",
											"lchown32",
											"lgetxattr",
											"link",
											"linkat",
											"listen",
											"listxattr",
											"llistxattr",
											"lremovexattr",
											"lseek",
											"lsetxattr",
											"lstat",
											"lstat64",
											"madvise",
											"membarrier",
											"memfd_create",
											"mincore",
											"mkdir",
											"mkdirat",
											"mknod",
											"mknodat",
											"mmap",
											"mmap2",
											"mount",
											"mprotect",
											"mq_getsetattr",
											"mq_notify",
											"mq_open",
											"mq_timedreceive",
											"mq_timedreceive_time64",
											"mq_timedsend",
											"mq_timedsend_time64",
											"mq_unlink",
											"mremap",
											"msgctl",
											"msgget",
											"msgrcv",
											"msgsnd",
											"msync",
											"munmap",
											"nanosleep",
											"newfstatat",
											"open",
											"openat",
											"openat2",
											"pause",
											"pidfd_open",
											"pipe",
											"pipe2",
											"poll",
											"ppoll",
											"ppoll_time64",
											"prctl",
											"pread64",
											"preadv",
											"preadv2",
											"prlimit64",
											"pselect6",
											"pselect6_time64",
											"pwrite64",
											"pwritev",
											"pwritev2",
											"read",
											"readahead",
											"readlink",
											"readlinkat",
											"readv",
											"recv",
											"recvfrom",
											"recvmmsg",
											"recvmmsg_time64",
											"recvmsg",
											"removexattr",
											"rename",
											"renameat",
											"renameat2",
											"restart_syscall",
											"rmdir",
											"rseq",
											"rt_sigaction",
											"rt_sigpending",
											"rt_sigprocmask",
											"rt_sigqueueinfo",
											"rt_sigreturn",
											"rt_sigsuspend",
											"rt_sigtimedwait",
											"rt_sigtimedwait_time64",
											"rt_tgsigqueueinfo",
											"sched_get_priority_max",
											"sched_get_priority_min",
											"sched_getaffinity",
											"sched_getattr",
											"sched_getparam",
											"sched_getscheduler",
											"sched_rr_get_interval",
											"sched_rr_get_interval_time64",
											"sched_yield",
											"seccomp",
											"select",
											"semctl",
											"semget",
											"semop",
											"semtimedop",
											"semtimedop_time64",
											"send",
											"sendfile",
											"sendfile64",
											"sendmmsg",
											"sendmsg",
											"sendto",
											"set_robust_list",
											"set_tid_address",
											"setfsgid",
											"setfsgid32",
											"setfsuid",
											"setfsuid32",
											"setgid",
											"setgid32",
											"setgroups",
											"setgroups32",
											"setitimer",
											"setpgid",
											"setpriority",
											"setregid",
											"setregid32",
											"setresgid",
											"setresgid32",
											"setresuid",
											"setresuid32",
											"setreuid",
											"setreuid32",
											"setrlimit",
											"setsid",
											"setsockopt",
											"setuid",
											"setuid32",
											"setxattr",
											"shmat",
											"shmctl",
											"shmdt",
											"shmget",
											"shutdown",
											"sigaltstack",
											"signalfd",
											"signalfd4",
											"socket",
											"socketcall",
											"socketpair",
											"splice",
											"stat",
											"stat64",
											"statfs",
											"statfs64",
											"statx",
											"symlink",
											"symlinkat",
											"sync",
											"sync_file_range",
											"syncfs",
											"sysinfo",
											"tee",
											"tgkill",
											"time",
											"timer_create",
											"timer_delete",
											"timer_getoverrun",
											"timer_gettime",
											"timer_gettime64",
											"timer_settime",
											"timer_settime64",
											"timerfd_create",
											"timerfd_gettime",
											"timerfd_gettime64",
											"timerfd_settime",
											"timerfd_settime64",
											"times",
											"tkill",
											"truncate",
											"truncate64",
											"ugetrlimit",
											"umask",
											"umount2",
											"uname",
											"unshare",
											"unlink",
											"unlinkat",
											"utime",
											"utimensat",
											"utimensat_time64",
											"utimes",
											"vfork",
											"wait4",
											"waitid",
											"waitpid",
											"write",
											"writev",
										},
									},
									{
										"action": "SCMP_ACT_ERRNO",
										"names": []string{
											"acct",
											"bdflush",
											"bpf",
											"cachestat",
											"clock_settime",
											"clock_settime64",
											"delete_module",
											"finit_module",
											"fsconfig",
											"fsmount",
											"fsopen",
											"fspick",
											"init_module",
											"ioperm",
											"iopl",
											"kcmp",
											"kexec_file_load",
											"kexec_load",
											"keyctl",
											"lookup_dcookie",
											"map_shadow_stack",
											"mbind",
											"memfd_secret",
											"migrate_pages",
											"modify_ldt",
											"mount_setattr",
											"move_mount",
											"move_pages",
											"name_to_handle_at",
											"nfsservctl",
											"nice",
											"oldfstat",
											"oldlstat",
											"oldolduname",
											"oldstat",
											"olduname",
											"open_by_handle_at",
											"open_tree",
											"pciconfig_iobase",
											"pciconfig_read",
											"pciconfig_write",
											"perf_event_open",
											"pivot_root",
											"process_madvise",
											"process_vm_readv",
											"process_vm_writev",
											"ptrace",
											"query_module",
											"quotactl",
											"reboot",
											"set_mempolicy",
											"setdomainname",
											"sethostname",
											"setns",
											"settimeofday",
											"sgetmask",
											"ssetmask",
											"stime",
											"swapoff",
											"swapon",
											"syscall",
											"sysfs",
											"syslog",
											"uselib",
											"userfaultfd",
											"ustat",
											"vhangup",
											"vm86",
											"vm86old",
											"vmsplice",
										},
									},
								},
							},
						},
					},
					"install": map[string]interface{}{
						"image": installerUrl,
						"disk":  "/dev/sda",
					},
					"nodeLabels": map[string]interface{}{
						"node.kubernetes.io/exclude-from-external-load-balancers": map[string]interface{}{
							"$patch": "delete",
						},
						// "config" tells longhorn-manager to build the node's disks from
						// the annotation below rather than from defaultDataPath. It is
						// only honoured while the node still has no disk at all, so it
						// shapes a freshly provisioned node; an existing node keeps the
						// disks recorded in its nodes.longhorn.io object.
						"node.longhorn.io/create-default-disk": "config",
					},
					"nodeAnnotations": map[string]interface{}{
						"node.longhorn.io/default-disks-config": string(longhornDisks),
					},
					"network": map[string]interface{}{
						"nameservers": []string{
							"213.186.33.99",
							"2001:4860:4860::8888",
							//"2001:41d0:3:163::1",
							"8.8.8.8",
							"2001:4860:4860::8844",
						},
						"extraHostEntries": []map[string]interface{}{
							{
								"ip": serverNetwork.Routing.Ipv4.Ip,
								"aliases": []string{
									authHost,
									adminAuthHost,
									// The node resolves nothing under .weebo.poc: its
									// nameservers are OVH and Google, and the name only
									// exists inside the cluster. Without this the kubelet
									// cannot pull from the registry at all: it fails on
									// "no such host", long before any credential is used.
									registryHost,
									// Needed when pulling image from angos ?
									s3Host,
								},
							},
						},
						"interfaces": []map[string]interface{}{
							{
								"addresses": []string{
									strings.ReplaceAll(serverNetwork.Routing.Ipv6.Ip, "/128", "/48"),
								},
								"interface": "eth0",
								"dhcp":      true,
								"dhcpOptions": map[string]interface{}{
									"ipv4": true,
									"ipv6": false,
								},
								"routes": []map[string]interface{}{
									{
										"network": "::/0",
										"gateway": serverNetwork.Routing.Ipv6.Gateway,
									},
								},
							},
						},
					},
				},
			}
			// The Weebo PKI, if this cluster has already produced one. The bundle
			// is whatever `task vault:ca-bundle` last read out of Vault's own
			// pki/pki_int mounts, so it belongs to THIS cluster and cannot be a
			// leftover from the last one.
			//
			// Absent is the normal state of a fresh provision: Vault does not exist
			// yet, neither does the registry, and the node comes up trusting
			// neither. Run the task and `pulumi up` again once the PKI is up.
			// Pinning the certificates in this file instead would make
			// reprovisioning carry a CA no live component signs with.
			var caPEM []byte
			switch ca, readErr := os.ReadFile(clusterCABundle); {
			case readErr == nil:
				caPEM = ca
			case os.IsNotExist(readErr):
				ctx.Log.Warn(fmt.Sprintf(
					"%s is missing, so the nodes get no TLS trust for %s or %s: pulls "+
						"from the registry will fail on an unknown authority, and the "+
						"apiserver falls back to OIDC_CERT for the issuer. Run `task "+
						"vault:ca-bundle` once the PKI exists, then apply again.",
					clusterCABundle, registryHost, authHost), nil)
			default:
				return "", fmt.Errorf("failed to read %s: %w", clusterCABundle, readErr)
			}

			// The OIDC authenticator, gated on the three inputs it needs. All
			// three are produced by the cluster this very config provisions -- the
			// issuer and its client are dex, the CA is Vault's PKI -- so on a
			// reprovision none of them exists yet, and failing the apply here would
			// block the very run that brings them up. Missing inputs drop the
			// authenticator instead: the cluster comes up reachable through the
			// Talos admin kubeconfig alone, and the apply that follows dex being up
			// wires OIDC in. Nothing else in this config depends on this block.
			if authEnabled {
				oidcIssuerUrl := os.Getenv("OIDC_ISSUER_URL")
				oidcClientID := os.Getenv("OIDC_CLIENT_ID")
				// What the apiserver checks the issuer's serving certificate
				// against. It has to be the CA, not the issuer's own leaf: a leaf
				// pinned here stops matching the day cert-manager renews it, and
				// from then on every token is rejected on an x509 error. This is
				// also the only place that trust can go -- machine.registries below
				// is containerd's, so a CA parked there is invisible to the
				// apiserver.
				//
				// OIDC_CERT stays as the fallback, for an issuer signed by
				// something other than the cluster PKI.
				issuerCA := string(caPEM)
				if issuerCA == "" {
					issuerCA = os.Getenv("OIDC_CERT")
				}

				var missing []string
				for _, input := range []struct{ name, value string }{
					{"OIDC_ISSUER_URL", oidcIssuerUrl},
					{"OIDC_CLIENT_ID", oidcClientID},
					{clusterCABundle + " (or OIDC_CERT)", issuerCA},
				} {
					if input.value == "" {
						missing = append(missing, input.name)
					}
				}

				if len(missing) > 0 {
					ctx.Log.Warn(fmt.Sprintf(
						"authEnabled is set but these inputs are missing: %s. The cluster "+
							"therefore gets no OIDC authenticator, and only the Talos admin "+
							"kubeconfig reaches it. Expected on a reprovision: run `task "+
							"vault:ca-bundle`, `task pulunit:vault:OIDC_URL` and `task "+
							"pulunit:vault:OIDC_CLIENT_ID` once Vault and dex are up, then "+
							"apply again.",
						strings.Join(missing, ", ")), nil)
				} else {
					authConfig, authErr := authenticationConfig(oidcIssuerUrl, oidcClientID, issuerCA)
					if authErr != nil {
						return "", authErr
					}
					conf["cluster"].(map[string]interface{})["apiServer"].(map[string]interface{})["extraArgs"].(map[string]interface{})["authentication-config"] = "/var/lib/apiserver/authentication.yaml"
					conf["cluster"].(map[string]interface{})["apiServer"].(map[string]interface{})["extraVolumes"] = []map[string]interface{}{
						{
							"hostPath":  "/var/lib/apiserver",
							"mountPath": "/var/lib/apiserver",
							"readonly":  true,
						},
					}
					conf["machine"].(map[string]interface{})["files"] = []map[string]interface{}{
						{
							"permissions": 0644,
							"path":        "/var/lib/apiserver/authentication.yaml",
							"op":          "create",
							"content":     authConfig,
						},
					}
				}
			}
			// Trust for the one registry this cluster serves itself. This block is
			// containerd's alone: it is consulted when the kubelet pulls an image
			// and by nothing else, so no other component reaching a .weebo.poc
			// name -- the apiserver talking to the OIDC issuer above, in
			// particular -- gains anything from an entry here.
			//
			// Scoped to that host rather than appended to the node's CA bundle, so
			// the internal PKI vouches for this name and for nothing else.
			if len(caPEM) > 0 {
				conf["machine"].(map[string]interface{})["registries"] = map[string]interface{}{
					"config": map[string]interface{}{
						registryHost: map[string]interface{}{
							"tls": map[string]interface{}{
								"ca": base64.StdEncoding.EncodeToString(caPEM),
							},
						},
					},
				}
			}

			swapJsonPatchConfig, err := json.Marshal(conf)
			if err != nil {
				return "", fmt.Errorf("failed to marshal JSON patch config: %w", err)
			}

			return string(swapJsonPatchConfig), nil
		}).(pulumi.StringOutput)

		_, err = local.NewFile(ctx, "patchJson", &local.FileArgs{
			Content:  jsonPatchConfig,
			Filename: pulumi.String("patch.json"),
		})
		if err != nil {
			return err
		}

		jsonPatchUserVolume, err := json.Marshal(map[string]interface{}{
			"apiVersion": "v1alpha1",
			"kind":       "UserVolumeConfig",
			"name":       "staticdisk",
			"provisioning": map[string]interface{}{
				"diskSelector": map[string]interface{}{
					"match": "disk.dev_path == '/dev/sdb'",
				},
				"minSize": "460GB",
			},
		})
		if err != nil {
			return err
		}

		jsonPatchNetbirdConfig, err := json.Marshal(map[string]interface{}{
			"apiVersion": "v1alpha1",
			"kind":       "ExtensionServiceConfig",
			"name":       "netbird",
			"environment": []string{
				fmt.Sprintf("NB_SETUP_KEY=%s", os.Getenv("NETBIRD_SETUP_KEY")),
				fmt.Sprintf("NB_MANAGEMENT_URL=https://%s:443", os.Getenv("NETBIRD_DOMAIN")),
				fmt.Sprintf("NB_ADMIN_URL=https://%s:443", os.Getenv("NETBIRD_DOMAIN")),
			},
		})

		configPatches := pulumi.StringArray{
			jsonPatchConfig,
			pulumi.String(string(jsonPatchUserVolume)),
			pulumi.String(string(jsonPatchNetbirdConfig)),
		}

		// Talos ingress firewall: everything addressed to the host is dropped
		// unless a rule below lets it in. It filters the host's INPUT chain
		// only, so what it covers is Talos itself (apid, trustd), the static
		// pods and every hostNetwork listener (cilium-agent, hubble).
		//
		// Traefik's 80/443 are NOT covered and need no rule: the LoadBalancer
		// and its NodePorts are DNATed to the pod by Cilium's eBPF on eth0
		// before netfilter sees the packet. Same for anything pod-bound.
		//
		// Pods reaching the host (metrics-server -> kubelet, hubble-relay ->
		// 4244, anything -> kubernetes.default -> 6443) arrive with their pod
		// IP, hence podSubnets on those rules. The node talking to itself goes
		// through lo, which Talos always accepts, as it does established
		// traffic and ICMP/ICMPv6.
		//
		// Left closed on purpose, all on ::: today: etcd 2379/2380 (single
		// member, the apiserver uses loopback), trustd 50001 (only joining
		// nodes ask it), VXLAN 8472 (no peer node; open, it lets anyone inject
		// frames into the pod network).
		//
		// ADMIN_CIDRS (comma separated, IPv4 and/or IPv6, in the root .env) is
		// who keeps apid and the apiserver. A block policy with no admin source
		// would lock talosctl out, and on a single node the only way back is a
		// reinstall. A missing value used to be a warning, which is how the node
		// ran with no firewall until 2026-11-21: it now fails the run, and
		// ADMIN_CIDRS=none is the explicit way to go without a firewall.
		//
		// netbirdCIDRs is the second way in, should ADMIN_CIDRS go stale (new
		// home IP): peers reach the node's own netbird address on wt0 with
		// their netbird IP. It is the account's network as the node sees it
		// (`talosctl get addresses`, wt0: 100.64.45.25/16 and a /64 v6); it is
		// not a substitute for ADMIN_CIDRS, since it dies with the extension.
		netbirdCIDRs := []string{"100.64.0.0/16", "fd67:3c3d:53b7:8bb7::/64"}
		if adminCIDRs := strings.FieldsFunc(os.Getenv("ADMIN_CIDRS"), func(r rune) bool {
			return r == ',' || r == ' '
		}); len(adminCIDRs) == 0 {
			return fmt.Errorf("ADMIN_CIDRS is not set: without it the node gets no ingress firewall " +
				"and apid, kubelet, etcd and hubble are reachable from the internet; set ADMIN_CIDRS=none to accept that")
		} else if len(adminCIDRs) == 1 && adminCIDRs[0] == "none" {
			ctx.Log.Warn("ADMIN_CIDRS=none: the node gets no ingress firewall.", nil)
		} else {
			subnets := func(cidrs ...[]string) []map[string]interface{} {
				var out []map[string]interface{}
				for _, list := range cidrs {
					for _, cidr := range list {
						out = append(out, map[string]interface{}{"subnet": cidr})
					}
				}
				return out
			}
			firewall := []map[string]interface{}{
				{
					"apiVersion": "v1alpha1",
					"kind":       "NetworkDefaultActionConfig",
					"ingress":    "block",
				},
				{
					// talosctl. Pods included so the netbird routing peer
					// (exit-node-ingress) masquerades admins in from the VPN.
					"name":         "apid",
					"portSelector": map[string]interface{}{"ports": []int{50000}, "protocol": "tcp"},
					"ingress":      subnets(adminCIDRs, netbirdCIDRs, podSubnets),
				},
				{
					// kubectl, and every in-cluster client of
					// kubernetes.default (ArgoCD, operators, cilium...).
					"name":         "kube-apiserver",
					"portSelector": map[string]interface{}{"ports": []int{6443}, "protocol": "tcp"},
					"ingress":      subnets(adminCIDRs, netbirdCIDRs, podSubnets),
				},
				{
					// metrics-server, kubeletstats, `kubectl logs/exec`
					// (the apiserver dials it over loopback).
					"name":         "kubelet",
					"portSelector": map[string]interface{}{"ports": []int{10250}, "protocol": "tcp"},
					"ingress":      subnets(podSubnets),
				},
				{
					// 4240: cilium-health from its health endpoint.
					// 4244: hubble server, read by hubble-relay.
					"name":         "cilium",
					"portSelector": map[string]interface{}{"ports": []interface{}{4240, 4244}, "protocol": "tcp"},
					"ingress":      subnets(podSubnets),
				},
				{
					// KubeArmor's hostNetwork daemon: 32767 is the gRPC log
					// feed kubearmor-relay (and `karmor logs`) reads, 32766
					// its health server.
					"name":         "kubearmor",
					"portSelector": map[string]interface{}{"ports": []interface{}{32766, 32767}, "protocol": "tcp"},
					"ingress":      subnets(podSubnets),
				},
				{
					// Host DNS (169.254.116.108): CoreDNS forwards to it
					// (forwardKubeDNSToHost, on by default). Talos may
					// already let it through; explicit costs nothing.
					"name":         "host-dns-udp",
					"portSelector": map[string]interface{}{"ports": []int{53}, "protocol": "udp"},
					"ingress":      subnets(podSubnets),
				},
				{
					"name":         "host-dns-tcp",
					"portSelector": map[string]interface{}{"ports": []int{53}, "protocol": "tcp"},
					"ingress":      subnets(podSubnets),
				},
			}
			for _, rule := range firewall[1:] {
				rule["apiVersion"] = "v1alpha1"
				rule["kind"] = "NetworkRuleConfig"
			}
			for _, doc := range firewall {
				patch, err := json.Marshal(doc)
				if err != nil {
					return fmt.Errorf("failed to marshal firewall patch: %w", err)
				}
				configPatches = append(configPatches, pulumi.String(string(patch)))
			}
		}

		// Apply the configuration and Bootstrap the cluster
		configurationApply, err := machine.NewConfigurationApply(ctx, "configurationApply", &machine.ConfigurationApplyArgs{
			ClientConfiguration:       secrets.ClientConfiguration,
			MachineConfigurationInput: configuration.MachineConfiguration(),
			Node:                      pulumi.String(serverNetwork.Routing.Ipv4.Ip),
			Endpoint:                  pulumi.String(serverNetwork.Routing.Ipv4.Ip),
			ConfigPatches:             configPatches,
		}, pulumi.DependsOn([]pulumi.Resource{
			reinstall,
		}))
		if err != nil {
			return fmt.Errorf("failed to create configuration apply: %w", err)
		}

		bootstrap, err := machine.NewBootstrap(ctx, "bootstrap", &machine.BootstrapArgs{
			Node:                pulumi.String(serverNetwork.Routing.Ipv4.Ip),
			ClientConfiguration: secrets.ClientConfiguration,
		}, pulumi.DependsOn([]pulumi.Resource{
			configurationApply,
			reinstall,
		}))
		if err != nil {
			return fmt.Errorf("failed to create bootstrap: %w", err)
		}

		// Create the kubeconfig file
		kubeconfig, err := cluster.NewKubeconfig(ctx, "kubeconfig", &cluster.KubeconfigArgs{
			ClientConfiguration: cluster.KubeconfigClientConfigurationArgs{
				CaCertificate:     secrets.ClientConfiguration.CaCertificate(),
				ClientCertificate: secrets.ClientConfiguration.ClientCertificate(),
				ClientKey:         secrets.ClientConfiguration.ClientKey(),
			},
			Endpoint: pulumi.String(serverNetwork.Routing.Ipv4.Ip),
			Node:     pulumi.String(serverNetwork.Routing.Ipv4.Ip),
		}, pulumi.DependsOn([]pulumi.Resource{
			bootstrap,
		}))
		if err != nil {
			return fmt.Errorf("failed to create kubeconfig: %w", err)
		}

		fileKubeconfig, err := local.NewFile(ctx, "kubeconfig", &local.FileArgs{
			Content:  kubeconfig.KubeconfigRaw,
			Filename: pulumi.String("../0.config/kubeconfig.yaml"),
		}, pulumi.DependsOn([]pulumi.Resource{
			kubeconfig,
		}))
		if err != nil {
			return err
		}

		// Install Cilium
		ciliumValues, err := os.ReadFile("cilium-values.yaml")
		if err != nil {
			return fmt.Errorf("failed to read cilium values file: %w", err)
		}

		ciliumInstall, err := cilium.NewInstall(ctx, "ciliumInstall", &cilium.InstallArgs{
			Version: pulumi.String(ciliumVersion),
			Sets: pulumi.StringArray{
				pulumi.Sprintf("k8sServiceHost=%s", serverNetwork.Routing.Ipv4.Ip),
			},
			Values: pulumi.String(string(ciliumValues)),
			// Helm's --reset-values: the release becomes the chart defaults +
			// cilium-values.yaml + Sets. The provider default (reset-then-reuse)
			// kept every value ever set, so a key removed from the file stayed.
			Reset:          pulumi.Bool(true),
			Reusethenreuse: pulumi.Bool(false),
			// cilium-cli's status wait can hang forever after Helm finishes
			// (seen on 1.18.16); the runbook waits on the rollouts instead.
			Wait: pulumi.Bool(false),
		}, pulumi.DependsOn([]pulumi.Resource{
			kubeconfig,
			fileKubeconfig,
		}))

		if err != nil {
			return fmt.Errorf("failed to create Cilium install: %w", err)
		}

		// Install Hubble for cilium
		_, err = cilium.NewHubble(ctx, "example", &cilium.HubbleArgs{
			Ui: pulumi.Bool(true),
		}, pulumi.DependsOn([]pulumi.Resource{
			ciliumInstall,
		}))

		if err != nil {
			return fmt.Errorf("failed to create Hubble: %w", err)
		}
		return nil
	})
}
