// Which operations may be requested, and what it takes to approve them.
// Anything not permitted here is refused. If several rules match, the one that
// needs the most approvals wins. Executors enforce their own local minimum too.

@id("sandbox")
@approvals("1")
@groups("approvers")
permit (principal, action, resource)
when { context.provider == "sandbox" };

@id("reversible-changes")
@approvals("1")
@groups("approvers")
permit (principal, action, resource)
when { context.provider != "sandbox" && context.reversible };

@id("irreversible-changes")
@approvals("2")
@groups("approvers")
permit (principal, action, resource)
when { context.provider != "sandbox" && !context.reversible };

@id("no-admin-policies")
forbid (principal, action == Action::"aws.iam.attach_role_policy", resource)
when { context.parameters.policy_arn == "arn:aws:iam::aws:policy/AdministratorAccess" };
