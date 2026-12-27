package scan

import (
	"regexp"
	"strings"
)

const (
	laneDependencyPolicy = "dependency-policy"
	laneTestRisk         = "test-risk"
)

var (
	reWorkflowPRT         = regexp.MustCompile(`(?m)^\s*(?:-\s*)?pull_request_target\s*:?\s*$|^\s*on:\s*(?:pull_request_target|\[[^\]]*pull_request_target[^\]]*\])\s*$`)
	reWorkflowRun         = regexp.MustCompile(`(?m)^\s*(?:-\s*)?workflow_run\s*:?\s*$|^\s*on:\s*(?:workflow_run|\[[^\]]*workflow_run[^\]]*\])\s*$`)
	reWorkflowWritePerm   = regexp.MustCompile(`(?m)^\s*permissions:\s*write-all\s*$|^\s*(?:contents|pull-requests|issues|actions|id-token):\s*write\s*$`)
	reWorkflowEventInline = regexp.MustCompile(`(?s)\brun:\s*(?:\||>|[^\n]*).{0,800}\$\{\{\s*github\.event\.(?:pull_request|issue|comment|review|discussion|head_commit)\.`)
	reWorkflowUses        = regexp.MustCompile(`(?m)^\s*-?\s*uses:\s*([^@\s]+)@([^\s#]+)`)
	reHexSHA40            = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
	reCurlPipeShell       = regexp.MustCompile(`(?i)\b(?:curl|wget)\b[^\n|;]{0,200}\|\s*(?:sudo\s+)?(?:sh|bash)\b`)

	reDockerFrom      = regexp.MustCompile(`(?mi)^FROM\s+(?:--platform=\S+\s+)?(?:[^@\s:]+|[^@\s]+:latest)\s*$`)
	reDockerUser      = regexp.MustCompile(`(?mi)^USER\s+(.+)$`)
	reDockerRemoteAdd = regexp.MustCompile(`(?mi)^ADD\s+(?:--\S+\s+)*https?://`)
	reDockerSecretEnv = regexp.MustCompile(`(?mi)^(?:ARG|ENV)\s+.*(?:token|secret|password|passwd|pwd|api[_-]?key|client[_-]?secret)`)

	reK8sAPI       = regexp.MustCompile(`(?m)^\s*apiVersion:\s*(?:apps/|batch/|networking\.k8s\.io/|rbac\.authorization\.k8s\.io/|v1\b)`)
	reK8sKind      = regexp.MustCompile(`(?m)^\s*kind:\s*(?:Pod|Deployment|StatefulSet|DaemonSet|Job|CronJob|ReplicaSet|Service|Ingress)\s*$`)
	reK8sWorkload  = regexp.MustCompile(`(?m)^\s*kind:\s*(?:Pod|Deployment|StatefulSet|DaemonSet|Job|CronJob|ReplicaSet)\s*$`)
	reK8sHostNS    = regexp.MustCompile(`(?m)^\s*host(?:Network|PID|IPC):\s*true\s*$`)
	reK8sPriv      = regexp.MustCompile(`(?m)^\s*privileged:\s*true\s*$`)
	reK8sHostPath  = regexp.MustCompile(`(?m)^\s*hostPath:\s*$`)
	reK8sHostPort  = regexp.MustCompile(`(?m)^\s*hostPort:\s*[1-9][0-9]*\s*$`)
	reK8sPrivEsc   = regexp.MustCompile(`(?m)^\s*allowPrivilegeEscalation:\s*true\s*$`)
	reK8sRootUser  = regexp.MustCompile(`(?m)^\s*runAsUser:\s*0\s*$`)
	reK8sCapsAdd   = regexp.MustCompile(`(?m)^\s*-\s*(?:SYS_ADMIN|NET_ADMIN|ALL)\s*$`)
	reTFPublicCIDR = regexp.MustCompile(`cidr_blocks\s*=\s*\[[^\]]*"0\.0\.0\.0/0"[^\]]*\]|ipv6_cidr_blocks\s*=\s*\[[^\]]*"::/0"[^\]]*\]`)
	reTFAdminPort  = regexp.MustCompile(`(?s)(?:ingress\s*\{|resource\s+"aws_security_group_rule"[^}]*type\s*=\s*"ingress")[^}]{0,800}(?:from_port\s*=\s*(?:22|3389)|to_port\s*=\s*(?:22|3389))[^}]{0,800}(?:"0\.0\.0\.0/0"|"::/0")`)
	reTFIAMWild    = regexp.MustCompile(`(?s)(?:actions?\s*=\s*\[[^\]]*"\*"[^\]]*\].{0,500}resources?\s*=\s*\[[^\]]*"\*"[^\]]*\]|"Action"\s*:\s*(?:"\*"|\[[^\]]*"\*"[^\]]*\]).{0,500}"Resource"\s*:\s*(?:"\*"|\[[^\]]*"\*"[^\]]*\]))`)
	reTFPublicS3   = regexp.MustCompile(`acl\s*=\s*"(?:public-read|public-read-write|website)"`)
	reTFS3NoBlock  = regexp.MustCompile(`(?s)resource\s+"aws_s3_bucket_public_access_block"[^}]*\{[^}]{0,1000}(?:block_public_acls|block_public_policy|ignore_public_acls|restrict_public_buckets)\s*=\s*false`)
	reTFPublicDB   = regexp.MustCompile(`publicly_accessible\s*=\s*true`)
	reTFNoEncrypt  = regexp.MustCompile(`\b(?:encrypted|storage_encrypted|server_side_encryption|kms_key_id)\s*=\s*(?:false|null|""|0)\b`)
)

func linesText(lines []sourceLine) string {
	var b strings.Builder
	for i, entry := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(entry.text)
	}
	return b.String()
}

func lineNumberAtOffset(text string, offset int) int {
	if offset < 0 {
		return 1
	}
	if offset > len(text) {
		offset = len(text)
	}
	return strings.Count(text[:offset], "\n") + 1
}

func recordArtifactFinding(risk *FileRisk, add func(int, string, string), text string, offset int, points int, lane, reason string) {
	add(points, lane, reason)
	lineNo := lineNumberAtOffset(text, offset)
	snippet := ""
	if offset >= 0 && offset <= len(text) {
		start := strings.LastIndexByte(text[:offset], '\n') + 1
		end := strings.IndexByte(text[offset:], '\n')
		if end < 0 {
			end = len(text)
		} else {
			end += offset
		}
		snippet = riskEvidenceText(text[start:end])
	}
	for i := range risk.ScoreComponents {
		if risk.ScoreComponents[i].Reason == reason && len(risk.ScoreComponents[i].Locations) < 3 {
			risk.ScoreComponents[i].EvidenceKind = "artifact-pattern"
			risk.ScoreComponents[i].Locations = append(risk.ScoreComponents[i].Locations, lineNo)
			if snippet != "" {
				risk.ScoreComponents[i].Evidence = append(risk.ScoreComponents[i].Evidence, snippet)
			}
			break
		}
	}
}

func addArtifactFileRisk(rel string, lines []sourceLine, risk *FileRisk, add func(int, string, string)) {
	text := linesText(lines)
	addWorkflowSecurityRisk(rel, text, risk, add)
	addContainerBuildRisk(rel, text, risk, add)
	addKubernetesSecurityRisk(rel, text, risk, add)
	addTerraformSecurityRisk(rel, text, risk, add)
	addMigrationSafetyRisk(rel, text, risk, add)
	addOpenAPIContractRisk(rel, text, risk, add)
	addDependencyHealthRisk(rel, text, risk, add)
}

func addWorkflowSecurityRisk(rel, text string, risk *FileRisk, add func(int, string, string)) {
	lower := strings.ToLower(rel)
	if !strings.HasPrefix(lower, ".github/workflows/") || !(strings.HasSuffix(lower, ".yml") || strings.HasSuffix(lower, ".yaml")) {
		return
	}
	prt := reWorkflowPRT.FindStringIndex(text)
	wrun := reWorkflowRun.FindStringIndex(text)
	if prt != nil {
		recordArtifactFinding(risk, add, text, prt[0], 12, laneSecurity, "workflow_security:pull_request_target")
	}
	if wrun != nil {
		recordArtifactFinding(risk, add, text, wrun[0], 6, laneSecurity, "workflow_security:workflow_run")
	}
	if (prt != nil || wrun != nil) && strings.Contains(text, "actions/checkout@") && strings.Contains(text, "github.event.pull_request.") {
		recordArtifactFinding(risk, add, text, strings.Index(text, "actions/checkout@"), 16, laneSecurity, "workflow_security:privileged_untrusted_checkout")
	}
	for _, m := range reWorkflowWritePerm.FindAllStringIndex(text, 3) {
		recordArtifactFinding(risk, add, text, m[0], 6, laneSecurity, "workflow_security:write_permissions")
	}
	for _, m := range reWorkflowEventInline.FindAllStringIndex(text, 3) {
		recordArtifactFinding(risk, add, text, m[0], 10, laneSecurity, "workflow_security:inline_event_context")
	}
	unpinned := 0
	for _, m := range reWorkflowUses.FindAllStringSubmatchIndex(text, -1) {
		action := text[m[2]:m[3]]
		ref := text[m[4]:m[5]]
		if strings.HasPrefix(action, "./") || strings.HasPrefix(action, "docker://") {
			continue
		}
		if !reHexSHA40.MatchString(ref) {
			unpinned++
			if unpinned <= 3 {
				recordArtifactFinding(risk, add, text, m[0], 4, laneSecurity, "workflow_security:unpinned_actions")
			}
		}
	}
	for _, m := range reCurlPipeShell.FindAllStringIndex(text, 3) {
		recordArtifactFinding(risk, add, text, m[0], 12, laneSecurity, "workflow_security:curl_pipe_shell")
	}
}

func addContainerBuildRisk(rel, text string, risk *FileRisk, add func(int, string, string)) {
	name := strings.ToLower(rel)
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	if name != "dockerfile" && name != "containerfile" && !strings.HasPrefix(name, "dockerfile.") && !strings.HasSuffix(name, ".dockerfile") {
		return
	}
	for _, m := range reDockerFrom.FindAllStringIndex(text, 3) {
		recordArtifactFinding(risk, add, text, m[0], 8, laneSecurity, "container_build:floating_base")
	}
	userMatches := reDockerUser.FindAllStringSubmatchIndex(text, -1)
	if len(userMatches) == 0 {
		recordArtifactFinding(risk, add, text, 0, 8, laneSecurity, "container_build:no_user")
	} else {
		last := userMatches[len(userMatches)-1]
		user := strings.ToLower(strings.TrimSpace(text[last[2]:last[3]]))
		if user == "0" || user == "root" || strings.HasPrefix(user, "root:") {
			recordArtifactFinding(risk, add, text, last[0], 10, laneSecurity, "container_build:root_user")
		}
	}
	addDockerfileAptRisks(text, risk, add)
	for _, m := range reCurlPipeShell.FindAllStringIndex(text, 3) {
		recordArtifactFinding(risk, add, text, m[0], 12, laneSecurity, "container_build:curl_pipe_shell")
	}
	if !strings.Contains(strings.ToLower(text), "checksum=") {
		for _, m := range reDockerRemoteAdd.FindAllStringIndex(text, 3) {
			recordArtifactFinding(risk, add, text, m[0], 8, laneSecurity, "container_build:remote_add_no_checksum")
		}
	}
	for _, m := range reDockerSecretEnv.FindAllStringIndex(text, 3) {
		recordArtifactFinding(risk, add, text, m[0], 10, laneSecurity, "container_build:secret_arg_or_env")
	}
}

func addDockerfileAptRisks(text string, risk *FileRisk, add func(int, string, string)) {
	current := ""
	startOffset := 0
	offset := 0
	for _, raw := range strings.Split(text, "\n") {
		lineLen := len(raw) + 1
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			offset += lineLen
			continue
		}
		if current == "" {
			startOffset = offset
			current = trimmed
		} else {
			current += " " + trimmed
		}
		offset += lineLen
		if strings.HasSuffix(current, `\`) {
			current = strings.TrimSpace(strings.TrimSuffix(current, `\`))
			continue
		}
		lower := strings.ToLower(current)
		if strings.HasPrefix(lower, "run ") {
			if strings.Contains(lower, "apt-get update") && !strings.Contains(lower, "apt-get install") {
				recordArtifactFinding(risk, add, text, startOffset, 6, laneSecurity, "container_build:apt_update_split")
			}
			if strings.Contains(lower, "apt-get install") && !strings.Contains(lower, "/var/lib/apt/lists") {
				recordArtifactFinding(risk, add, text, startOffset, 6, laneSecurity, "container_build:apt_cache_not_cleaned")
			}
		}
		current = ""
	}
}

func addKubernetesSecurityRisk(rel, text string, risk *FileRisk, add func(int, string, string)) {
	lower := strings.ToLower(rel)
	if !strings.HasSuffix(lower, ".yaml") && !strings.HasSuffix(lower, ".yml") {
		return
	}
	pathHint := strings.Contains(lower, "k8s") || strings.Contains(lower, "kubernetes") || strings.Contains(lower, "manifest") || strings.Contains(lower, "helm") || strings.Contains(lower, "chart") || strings.Contains(lower, "deploy")
	apiHint := reK8sAPI.MatchString(text)
	kindHint := reK8sKind.MatchString(text)
	if !(pathHint && (apiHint || kindHint) || apiHint && kindHint) {
		return
	}
	for _, check := range []struct {
		re     *regexp.Regexp
		points int
		reason string
	}{
		{reK8sPriv, 14, "kubernetes_security:privileged"},
		{reK8sHostNS, 12, "kubernetes_security:host_namespace"},
		{reK8sHostPath, 10, "kubernetes_security:host_path"},
		{reK8sHostPort, 6, "kubernetes_security:host_port"},
		{reK8sPrivEsc, 8, "kubernetes_security:allow_privilege_escalation"},
		{reK8sRootUser, 10, "kubernetes_security:run_as_root"},
		{reK8sCapsAdd, 8, "kubernetes_security:capabilities_add"},
	} {
		for _, m := range check.re.FindAllStringIndex(text, 3) {
			recordArtifactFinding(risk, add, text, m[0], check.points, laneSecurity, check.reason)
		}
	}
	if wm := reK8sWorkload.FindStringIndex(text); wm != nil {
		if !strings.Contains(text, "runAsNonRoot:") {
			recordArtifactFinding(risk, add, text, wm[0], 6, laneSecurity, "kubernetes_security:missing_run_as_non_root")
		}
		if !strings.Contains(text, "seccompProfile:") {
			recordArtifactFinding(risk, add, text, wm[0], 6, laneSecurity, "kubernetes_security:missing_seccomp_profile")
		}
	}
}

func addTerraformSecurityRisk(rel, text string, risk *FileRisk, add func(int, string, string)) {
	lower := strings.ToLower(rel)
	if !strings.HasSuffix(lower, ".tf") && !strings.HasSuffix(lower, ".tfvars") {
		return
	}
	for _, check := range []struct {
		re     *regexp.Regexp
		points int
		reason string
	}{
		{reTFPublicCIDR, 10, "terraform_security:public_cidr"},
		{reTFAdminPort, 14, "terraform_security:broad_admin_port"},
		{reTFIAMWild, 16, "terraform_security:iam_wildcard"},
		{reTFPublicS3, 12, "terraform_security:public_s3_acl"},
		{reTFS3NoBlock, 12, "terraform_security:s3_public_block_disabled"},
		{reTFPublicDB, 12, "terraform_security:public_database"},
		{reTFNoEncrypt, 10, "terraform_security:disabled_encryption"},
	} {
		for _, m := range check.re.FindAllStringIndex(text, 3) {
			recordArtifactFinding(risk, add, text, m[0], check.points, laneSecurity, check.reason)
		}
	}
}
