import type { Provider } from "./providers";

const uuid = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/;

const cluster = `kubectl apply -f - <<'END'
apiVersion: v1
kind: Namespace
metadata: {name: countersign}
---
apiVersion: v1
kind: ServiceAccount
metadata: {name: countersign, namespace: countersign}
---
apiVersion: v1
kind: Secret
type: kubernetes.io/service-account-token
metadata:
  name: countersign-key
  namespace: countersign
  annotations: {kubernetes.io/service-account.name: countersign}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata: {name: countersign}
rules:
- {apiGroups: [apps], resources: [deployments], verbs: [get, list, patch, delete]}
- {apiGroups: [apps], resources: [statefulsets], verbs: [list]}
- {apiGroups: [""], resources: [persistentvolumeclaims, services], verbs: [list]}
- {apiGroups: [""], resources: [namespaces], verbs: [get, delete]}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata: {name: countersign}
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: ClusterRole, name: countersign}
subjects:
- {kind: ServiceAccount, name: countersign, namespace: countersign}
END`;

export const hosts: Provider[] = [
  { id: "mongodb", name: "MongoDB", logos: ["mongodb"], text: "Deleting a collection",
    reach: "Each connection covers one database, on any host your server can reach.",
    proven: "This was tested on a real MongoDB server on a computer, not yet on Atlas or another host.",
    intro: ["On MongoDB Atlas, add a database user with a custom role instead. Elsewhere, run these in mongosh as an administrator, after changing the words in capitals. Make a password with ", "", "", "openssl rand -hex 24"],
    make: () => [["Open the database:", "use DATABASE"], ["Create a role that can look at collections and delete them, but not read documents:", "db.createRole({ role: \"countersign\", roles: [], privileges: [{ resource: { db: db.getName(), collection: \"\" }, actions: [\"listCollections\", \"collStats\", \"dropCollection\"] }] })"],
      ["Create a login with that role:", "db.createUser({ user: \"countersign\", pwd: \"PASSWORD\", roles: [\"countersign\"] })"]],
    after: "",
    give: "Paste an address in this form: mongodb+srv://countersign:PASSWORD@HOST/DATABASE for Atlas, or mongodb://countersign:PASSWORD@HOST:27017/DATABASE?tls=true elsewhere. If the login was created in another database, add authSource=NAME. Allow your Countersign server’s address in the database’s firewall.",
    find: <>Use the collection’s name exactly as the database shows it. Views cannot be deleted this way.</>,
    test: "Create a collection called countersign_test and ask to delete it.",
    problems: [["This address does not encrypt the connection", "Add ?tls=true to the end of the address."], ["The database did not answer", "Check the host, and allow your server’s address in the database’s firewall. A wrong password can also show this."], ["not authorized", "The login’s role lacks one of the three actions in step 2."]] },
  { id: "kubernetes", name: "Kubernetes", logos: ["kubernetes"], text: "Stopping or deleting an app, deleting a namespace",
    reach: "Each connection covers one cluster, and every namespace in it.",
    warn: "Your Countersign server must be able to reach the cluster’s address. A cluster on your own computer or a private network will not work. The key has no end date.",
    intro: ["Run this on a computer where kubectl is signed in to the cluster as an administrator. Check which cluster that is with ", "", "", "kubectl config current-context"],
    make: () => [["It creates a login that can stop and delete apps and delete namespaces, and can list what a namespace holds. It cannot read secrets:", cluster]],
    after: "",
    pipe: `kubectl -n countersign get secret countersign-key -o go-template='{"server":"'"$(kubectl config view --minify -o jsonpath='{.clusters[0].cluster.server}')"'","ca":"{{index .data "ca.crt"}}","token":"{{.data.token}}"}'`,
    find: <>Use the names of the namespace and the deployment. This lists them:</>, cli: ["kubectl get deployments --all-namespaces", "kubectl config get-contexts"],
    test: "Create a test deployment, ask to stop it, and approve it. Scale it up again to bring it back.",
    problems: [["Kubernetes could not be reached", "Your server cannot reach the cluster’s address, or a firewall blocks it."], ["Kubernetes answered 403", "The login lacks a permission. Run step 2 again."], ["That is not a cluster key", "The key was not ready yet. Wait a few seconds and run step 3 again."], ["The cluster needs this namespace", "default and the kube- namespaces are never deleted."]] },
  { id: "gitlab", name: "GitLab", logos: ["gitlab"], text: "Archiving or deleting a project, removing branch protection",
    reach: "Each connection covers one project on GitLab.com. Requests for any other project are refused on your server.",
    scope: { label: "Project ID", example: "41234567", pattern: /^[1-9][0-9]{0,14}$/, bad: "It is a number.", where: "In GitLab, open the project, then its menu (three dots) at the top right, and choose Copy project ID." },
    page: ["GitLab", "https://gitlab.com/"], open: <>then the project, <b>Settings</b>, <b>Access tokens</b>, and add a new token</>,
    fill: [["Token name", "countersign"], ["Expiration date", "30 days from now"], ["Role", "Owner. Maintainer is enough if you only want to remove branch protection."], ["Scopes", "api"]],
    after: "Create the token and copy it. It is shown once. Project tokens on GitLab.com need a paid plan. On the free plan, use a personal access token with the api scope. It reaches everything you can, although Countersign only uses it for this project.",
    find: <>Use the same Project ID as in step 1, and the branch’s name, such as <code>main</code>.</>, cli: ["", "glab auth status"],
    test: "Ask to archive a test project and approve it. Unarchive it in the project’s settings.",
    problems: [["GitLab answered 403", "The token’s role or scope is too low."], ["GitLab answered 404", "The Project ID is wrong, the token does not cover this project, or the branch is not protected."]] },
  { id: "netlify", name: "Netlify", logos: ["netlify"], text: "Turning off or deleting a site",
    reach: "Each connection covers one site. Requests for any other site are refused on your server.",
    warn: "Netlify has no limited keys. The one you create can do everything you can in Netlify, so your Countersign server must stay well protected.",
    scope: { label: "Site ID", example: "3970e0fe-8564-4903-9a55-c5f8de49fb8b", pattern: uuid, bad: "It has 36 characters, 0 to 9, a to f and dashes.", where: "In Netlify, open the project, then Project configuration, and copy the Project ID, also called Site ID." },
    page: ["Netlify’s applications page", "https://app.netlify.com/user/applications#personal-access-tokens"], open: <>choose <b>New access token</b></>,
    fill: [["Description", "countersign"], ["Expiration", "30 days"]],
    after: "Create the token and copy it. It is shown once.",
    find: <>Use the same Site ID as in step 1.</>, cli: ["", "netlify status"],
    test: "Ask to turn off a test site and approve it. Turn it on again in Netlify.",
    problems: [["Netlify answered 404", "The Site ID is wrong, or belongs to another account."]] },
  { id: "heroku", name: "Heroku", logos: ["heroku"], text: "Maintenance mode, deleting an app",
    reach: "One key reaches every app you can use in Heroku.",
    warn: "Deleting an app deletes its databases too. Approvers see a list of its add-ons, so read it before you approve.",
    intro: ["Run this on a computer signed in to Heroku’s command line", "", "", ""],
    make: () => [["It creates a key that ends after 30 days and cannot read your apps’ secrets:", "heroku authorizations:create --description countersign --scope read,write --expires-in 2592000"]],
    after: "Copy the value next to Token.",
    find: <>Use the app’s name, as Heroku shows it.</>, cli: ["heroku apps", "heroku whoami"],
    test: "Ask to put a test app in maintenance mode and approve it. Turn it off again in the app’s settings.",
    problems: [["Heroku answered 403", "The key’s scope is too low, or the app belongs to a team where you lack the permission."], ["Heroku answered 404", "The app’s name is wrong, or your account cannot see it."]] },
  { id: "terraform", name: "Terraform", logos: ["terraform"], text: "Applying a run, locking or deleting a workspace",
    reach: "This works with HCP Terraform, also called Terraform Cloud. One key reaches every workspace its team can use.",
    warn: "Approvers see how many things a run adds, changes and destroys, but not which ones. Open the run’s link and read the plan before you approve.",
    page: ["HCP Terraform", "https://app.terraform.io/"], open: <>then your organisation’s <b>Settings</b>, <b>API tokens</b>, <b>Team tokens</b></>,
    fill: [["Team", "A team made for Countersign"], ["Workspace access", "Permission to apply runs and lock. Deleting workspaces needs admin access."], ["Expiration", "30 days"]],
    after: "Create the token and copy it. It is shown once. Do not use an organisation token, because it cannot apply runs.",
    find: <>A run’s ID is at the end of its address and starts with <code>run-</code>. A workspace’s ID is on its overview page and starts with <code>ws-</code>.</>,
    test: "Ask to lock a test workspace and approve it. Then unlock it in HCP Terraform.",
    around: "In each workspace, turn off auto-apply and take away everyone else’s permission to apply runs. Otherwise runs can go ahead without approval.",
    problems: [["This run is not waiting for confirmation", "It is still planning, already finished, or its workspace applies runs by itself."], ["HCP Terraform answered 404", "The ID is wrong, or the team cannot use that workspace."], ["HCP Terraform answered 409", "The run changed, or the workspace still manages something. Nothing was done."]] },
];
