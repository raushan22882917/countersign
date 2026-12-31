import type { Provider } from "./providers";

const project = { label: "Project ID", example: "shop-test-123", pattern: /^[a-z][a-z0-9-]{4,28}[a-z0-9]$/, bad: "Use the ID with small letters, numbers and dashes, not the name or number.", where: "In the Google Cloud or Firebase console, open the project’s settings and copy the Project ID." };
const uuid = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/, notUuid = "It has 36 characters, like 0f47b100-583c-48e3-a4c0-aefc2c9bbcc1.";
const shell = "https://shell.cloud.google.com/";

// A service account with a role that holds only what these operations need.
const google = (id: string, role: string, permissions: string) => (p: string): [string, string][] => {
  const account = `${id}@${p}.iam.gserviceaccount.com`;
  return [["Create a role with only these permissions:", `gcloud iam roles create ${role} --project=${p} --title=${role} --permissions=${permissions}`],
    ["Create a service account:", `gcloud iam service-accounts create ${id} --project=${p}`],
    ["Give it the role:", `gcloud projects add-iam-policy-binding ${p} --member=serviceAccount:${account} --role=projects/${p}/roles/${role} --condition=None`],
    ["Create its key file:", `gcloud iam service-accounts keys create ${id}-${p}.json --iam-account=${account}`]];
};
const googleProblems: [string, string][] = [
  ["Key creation is not allowed on this service account", "Your Google organisation blocks key files. An organisation administrator would have to allow them for this project. Worlo has no other way to sign in to Google yet."],
  ["Google refused the key (400 invalid_grant)", "The key was deleted, or the server’s clock is wrong. Create a new key."],
  ["answered 403", "The role is missing or needs a minute to take effect, or that Google service is not turned on in this project."],
];

export const more: Provider[] = [
  { id: "googlecloud", name: "Google Cloud", logos: ["googlecloud"], text: "Stopping or deleting a VM, deleting a Cloud SQL instance",
    reach: "Each connection covers one Google Cloud project.", scope: project, only: true,
    intro: ["Run these in order, on a computer signed in to gcloud or in ", "Google Cloud Shell", shell],
    make: google("countersign", "countersign", "compute.instances.get,compute.instances.list,compute.instances.stop,compute.instances.delete,cloudsql.instances.get,cloudsql.instances.list,cloudsql.instances.delete"),
    file: (p) => `countersign-${p}.json`, after: "The key file has no end date, so replace it every 90 days.",
    find: <>Use the VM’s name and zone, or the Cloud SQL instance’s name. This lists VMs with their zones:</>, cli: ["gcloud compute instances list", "gcloud auth list"],
    test: "Create the smallest VM you can, ask to stop it, and approve it. Google charges for it until you delete it.",
    problems: [...googleProblems, ["Delete protection", "If approvers see delete protection turned on, Google refuses the deletion. Turn it off in Google Cloud first."]] },
  { id: "firebase", name: "Firebase", logos: ["firebase"], text: "Turning off a site, deleting a Firestore database",
    reach: "Each connection covers one Firebase project.", scope: project, only: true,
    intro: ["Run these in order, on a computer signed in to gcloud or in ", "Google Cloud Shell", shell],
    make: google("countersign-firebase", "countersignFirebase", "datastore.databases.getMetadata,datastore.databases.list,datastore.databases.delete,firebasehosting.sites.get,firebasehosting.sites.list,firebasehosting.sites.update"),
    file: (p) => `countersign-firebase-${p}.json`, after: "The key file has no end date, so replace it every 90 days.",
    find: <>For a site, use its Site ID from the Hosting page, such as <code>shop-test</code>. A project’s first Firestore database is usually called <code>(default)</code>.</>, cli: ["", "firebase login:list"],
    test: "Deploy a test site, ask to turn it off, and approve it. Deploy again to bring it back.",
    problems: googleProblems },
  { id: "azure", name: "Azure", logos: ["azure"], text: "Stopping or deleting a VM, deleting a resource group",
    reach: "Each connection covers one Azure subscription.", only: true,
    scope: { label: "Subscription ID", example: "0f47b100-583c-48e3-a4c0-aefc2c9bbcc1", pattern: uuid, bad: notUuid, where: "In the Azure portal, open Subscriptions and copy the Subscription ID." },
    warn: "Deleting a resource group deletes everything in it. Approvers see a list of what it holds, so read it before you approve.",
    intro: ["Run these in order in ", "Azure Cloud Shell", "https://shell.azure.com/", " (choose Bash)"],
    make: (s) => [["Create a role. It can read settings, and stop or delete VMs and delete groups:", `az role definition create --role-definition '{"Name":"Worlo ${s.slice(0, 8)}","Actions":["*/read","Microsoft.Compute/virtualMachines/deallocate/action","Microsoft.Compute/virtualMachines/delete","Microsoft.Resources/subscriptions/resourceGroups/delete"],"AssignableScopes":["/subscriptions/${s}"]}'`],
      ["Wait a minute, then create a login with that role:", `az ad sp create-for-rbac --name countersign-${s.slice(0, 8)} --role "Worlo ${s.slice(0, 8)}" --scopes /subscriptions/${s}`]],
    extra: [{ label: "tenant, from the result", example: "0f47b100-583c-48e3-a4c0-aefc2c9bbcc1", pattern: uuid, bad: notUuid }, { label: "appId, from the result", example: "a149cd25-409f-4e6c-82c1-7c9e34d8e8e8", pattern: uuid, bad: notUuid }],
    after: "The last command shows a tenant, an appId and a password once. The password is the key. It works for a year, so replace it every 90 days.",
    find: <>Use the names of the resource group and the VM, as Azure shows them.</>, cli: ["az vm list --output table", "az account show"],
    test: "Create a small VM in a new resource group, ask to stop it, and approve it. Azure charges for it until you delete it.",
    problems: [["Azure refused the key (401 invalid_client)", "The password is wrong or has ended. Create a new one and run the command again."], ["Azure refused the key (400", "The tenant or appId is wrong. Copy both again from the last command’s result."], ["Azure answered 403", "The role is missing, or needs a few minutes to take effect."], ["The deletion was accepted but the group is still there", "Something in the group may be locked. Azure shows the reason in the group’s activity log."]] },
  { id: "stripe", name: "Stripe", logos: ["stripe"], text: "Refunds, ending subscriptions, deleting customers",
    reach: "One key reaches every payment, customer and subscription in the Stripe account. Use a separate name for test and live.",
    warn: "With a live key, an approved refund sends real money. Start with a key from a Stripe sandbox. Approvers see whether a request is live or test.",
    page: ["Stripe’s API keys page", "https://dashboard.stripe.com/apikeys"], open: <>choose <b>Create secret key</b>, then custom permissions</>,
    fill: [["Name", "countersign"], ["PaymentIntents", "Read"], ["Charges and Refunds", "Write"], ["Subscriptions", "Write"], ["Customers", "Write"], ["Everything else", "None"]],
    after: "Create the key and copy it. It starts with rk_test_ or rk_live_. Do not choose full access: keys that start with sk_ are refused here. Replace it every 90 days.",
    find: <>In Stripe, open the payment, subscription or customer and copy its ID. They start with <code>pi_</code>, <code>sub_</code> and <code>cus_</code>. Write refund amounts as you would say them: 12.50, not 1250.</>,
    test: "In a sandbox, create a test subscription, ask to end it after this period, and approve it.",
    problems: [["Stripe answered 403", "The key lacks a permission. Edit it in Stripe so it matches the list above."], ["Stripe answered 400 or 402", "Stripe refused the change, for example because the balance is too low for the refund. Stripe’s log shows the reason."]] },
  { id: "postgres", name: "PostgreSQL", logos: ["postgres"], text: "Emptying or deleting a table",
    reach: "Each connection covers one database, on any host your computer can reach.",
    proven: "This was tested on a real PostgreSQL database on a computer, not yet on a hosted one.",
    intro: ["Run these in the database as an administrator, after changing the words in capitals. Make a password with ", "", "", "openssl rand -hex 24"],
    make: () => [["Create a login:", "create role countersign login password 'PASSWORD';"], ["Let it empty tables in the public schema:", "grant usage on schema public to countersign; grant select, truncate on all tables in schema public to countersign;"],
      ["Only if it should also delete tables. This gives it everything the tables’ owner can do:", "grant TABLE_OWNER to countersign;"]],
    after: "Tables you add later need the same permission.",
    give: "Paste an address in this form: postgres://countersign:PASSWORD@HOST:5432/DATABASE?sslmode=verify-full. Some hosts, such as Supabase and Amazon RDS, use their own certificates. For those use sslmode=require, which encrypts but does not prove which server answered. Allow your computer’s address in the database’s firewall.",
    find: <>Use the schema, usually <code>public</code>, and the table’s name exactly as the database shows them, including capitals.</>,
    test: "Create a table called countersign_test and ask to empty it.",
    problems: [["This address does not encrypt the connection", "Add ?sslmode=verify-full to the end of the address."], ["The database did not answer", "Check the host and port, and allow your computer’s address in the database’s firewall."], ["canceling statement due to lock timeout", "The table was busy for 10 seconds. Nothing changed. Ask again at a quieter time."], ["other objects depend on it", "Another table or view uses this table. Nothing changed."]] },
  { id: "mysql", name: "MySQL", logos: ["mysql"], text: "Emptying or deleting a table",
    reach: "Each connection covers one MySQL or MariaDB database, on any host your computer can reach.",
    proven: "This was tested on a real MariaDB database on a computer, not yet on MySQL itself or a hosted one.",
    intro: ["Run these in the database as an administrator, after changing the words in capitals. Make a password with ", "", "", "openssl rand -hex 24"],
    make: () => [["Create a login that works only from the computer that holds your keys. Replace ADDRESS with the address the database sees it under, such as localhost if both are the same computer:", `create user countersign@'ADDRESS' identified by 'PASSWORD';`], ["Let it read, empty and delete tables in one database. MySQL has one permission for emptying and deleting:", `grant select, drop on DATABASE.* to countersign@'ADDRESS';`]],
    after: "",
    give: "Paste an address in this form: mysql://countersign:PASSWORD@HOST:3306/DATABASE. The connection is always encrypted and the server’s certificate checked. If your host uses its own certificate, add ?tls=skip-verify, which encrypts but does not prove which server answered.",
    find: <>Use the table’s name exactly as the database shows it.</>,
    test: "Create a table called countersign_test and ask to empty it.",
    problems: [["The database did not answer", "Check the host and port, allow your computer’s address in the database’s firewall, and check the certificate note in step 3."], ["Access denied", "The password is wrong, or the login was created for another address."], ["Lock wait timeout exceeded", "The table was busy for 10 seconds. Ask again at a quieter time."]] },
];
