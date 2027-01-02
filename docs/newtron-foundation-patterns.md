# newtron foundation patterns (draft 28)

Status: draft for Aldrin's review. Wording improved by Claude from Aldrin's statements, then checked against those statements and tested with readers who had no other knowledge of newtron. `DESIGN_PRINCIPLES.md`, `DESIGN_PRINCIPLES_NEWTRON.md` and `CLAUDE.md` refer to it.

**Who this is for.** It is written primarily for coding agents that develop and extend newtron. It states what the implementation must satisfy, so that work on the code does not go off the rails by doing something these points do not permit.

## 1. What newtron is

newtron is opinionated network automation, driven by intent that is written down as specifications.

- **Intent** is what the operator wants the network to do.
- **Specifications** are that intent written as data: definitions of services, filters, policies and VPNs.
- **`topology.json`** lists, for each switch, the steps that build it.
- **Opinionated** means newtron defines what the automated network is allowed to do, and how each piece of its configuration is built.

newtron does not support brownfield: it does not take over a switch that was configured by hand or by another tool. This is the consequence of being opinionated.

## 2. newtron is a platform, not a workflow application

newtron is the base layer on which several higher-level systems can safely work together on the same network without driving it into incoherence. Workflow systems operate over it. newtron is not a workflow application and does not suggest a workflow. It will not, for example, tell an operator how to build a fabric from its primitives.

Examples of systems that operate over newtron are newtcon (a GUI), newtrun (test orchestration) and any orchestrator. The CLI, newtrun and newtlab use the same interfaces that newtcon does. These belong to such systems and not to newtron:

- testing a design, and gating a deployment on the result;
- deciding when a change is saved to `topology.json`;
- making sure a deployed specification is not edited, apart from the content that can change on day 2;
- going back to an earlier state;
- coordinating one change across several switches.

What newtron gives those systems:

- the building blocks and an API, so that robust testing of the designs newtron permits is possible;
- an actor architecture, which lets a workflow application transact with many switches simultaneously. newtron itself does not carry out a multi-device or multi-touch change in one pipeline: each pipeline changes one switch, and changes across switches come from the actions of a workflow engine, or of a user through the newtron CLI;
- a log of the work it was asked to perform, and the writing of `topology.json`, each only when a workflow system asks.

newtron protects its own coherence. It resists change on a switch that has drifted, for whatever reason. Drift has forms, and newtron resists change on these:

- the switch no longer holds what its own records say it should hold;
- a deployed specification was changed, other than the content of objects that follow the content-hashed approach.

The way back depends on the form. A switch that no longer holds what its records say is reconciled. A deployed specification may have been changed on purpose. Whether the change is desired or not, forcing the network to reconcile to it can be disruptive. So while what is deployed does not match the specification, newtron prefers to prevent any change, and the operator has to decide: reconcile, and potentially disrupt users, or restore the original definition. Restoring it errs on the side of not disrupting the production network.

A change to the content of a content-hashed object is not a reason to resist: those are the service features that can be changed on day 2 (pattern 8). Apart from them, deployed specifications should not be changed, and if one is, newtron resists too. A specification that is not deployed anywhere can be changed freely. This holds at least for now.

Deferred: what should happen when two newtron servers hold different specifications.

## 3. The promise

The operator has degrees of freedom about their network: the topology, and network-specific details such as policies and VPNs. The operator expresses them in specifications and `topology.json`, which together define what kind of network can be expressed. newtron's primitives, and the ways it allows them to be combined, ensure a working network whatever the operator chooses.

- **newtron guarantees the network design; it is not the design.** The design lives in the specifications, in `topology.json`, and in the code that renders the configuration that activates the network's behaviours.
- **A request newtron cannot turn into a working configuration is refused before anything is written.**
- **SONiC's bugs matter only where the design goes.** SONiC has millions of configuration permutations and many have latent bugs. None of them matters if the network design does not use them.
- **newtron's responsibility ends at correctly programming the switch's database.** Whether traffic flows is the role of the testing workflow (newtrun) before deployment and of an orchestrator after it.

## 4. Nodes and interfaces

newtron frames the network as nodes and interfaces. A node has a baseline, which exists to support a set of services. A service is a composite of primitives that serves some user or purpose. The usefulness of the network is delivered at each interface.

- A node lives in a network.
- The baseline is the precondition of every later change, on day 1 or day 2. It is not only a build matter. The simplest form of a build is just the baseline.
- An interface need not belong to a VPN. An IRB can be an ordinary IRB in the default routing table.
- A service is really a mini orchestration of primitives, and a critical role of that orchestration is cleanup. If a primitive falls into the context of a service, the service's cleanup orchestration acts on it, whether or not that primitive existed before the service.
- It is not advisable to take apart the members of a service composite.

## 5. One implementation per primitive

Primitives are the building blocks, and they are never duplicated. There is one set of code to create, read, update and delete a VLAN, a filter, a VRF, and so on. Any change to how VLANs work is made in the VLAN primitive.

- A service or a build that needs a VLAN goes through the VLAN primitive.

## 6. Build and change are two sides of one coin

A build is a device-level composite of service-level composites, defined in `topology.json`. It uses the same operations as a day-2 change.

- A build is a list of steps. It is not a unit.
- A build differs from a day-2 change because at t0 the switch is not serving anyone. A failed build is therefore reset and retried.
- A rebuild of a switch restarts the clock. It brings the switch back to t0 and is expected to be disruptive.
- A standalone primitive in `topology.json` is a legitimate member of a build. It is not advised for operators and is useful for testing.

## 7. The network does not follow a specification change by itself

The network must converge to specification. From a lifecycle perspective, the goal is to achieve this non-disruptively in a production network. Specifications may change at any time. The network cannot, and must not, follow such a change immediately. Each switch therefore stores records of the intent it was deployed with, with values rendered out. Those stored records are what is needed to move the network from its current state toward any new intent. Making this bullet-proof is the current challenge.

**What a record is**
- A record is an instance of a specification. It holds the concrete values that are unique to it, such as VLAN numbers, ports and addresses, and refers upward for the rest. It is the package of parameters given to the function that renders it.
- Records are kept on the switch, in its database: deployed intent is stored in the network, where it is authoritative, and not in a store kept somewhere in between. The switch is therefore the authority on what it has deployed, even if several newtron servers are running. A GUI can show that state without parsing configuration, ideally by following a record's upward references itself, and anyone can tell a blank switch from a provisioned one.

**Where each value is held**
- Information has a hierarchy: network, zone, node, shared object on a node, interface, service at an interface.
- A value is held once, at the level where it is unique, and everything below refers upward. A value that is unique to one record is recorded in it. A value that several records rely on, such as a shared filter, a device's AS number or the VNI of a MAC-VPN, is taken from the one source that is authoritative for all of them.
- What is deployed on a node and below it is held on the switch as records. Definitions — the network's, a zone's and the node's own — are held in the specifications.
- A value an operator gives directly to a primitive is recorded there. A record written on behalf of a composite carries a reference upward for any value that came from a higher level.
- Looking upward is the general rule. Cleanup is the one deliberate exception, because cleanup is a delicate matter: a record also keeps a local copy of the higher-level values its opposite needs, as a safeguard for situations where the editing of specifications is not tightly governed, such as a lab.

**Two stores with two jobs**
- `topology.json` is a t0 mechanism: it is only for bringing a switch to its intended, fully recomputed state, in a build or a rebuild. It is a subsystem that newtron offers to orchestrators.
- The records on the switch support changing a switch while it runs. After an interruption on a switch in service, the switch's records are used; `topology.json` is used only if the situation has reached the level of needing a rebuild.
- A switch with no records, regardless of why, is rebuilt. If the rebuilt switch still holds things that are unexpected against what `topology.json` carries, a reconcile follows.

**What can change on a deployed service**
- Some features can be changed while a service stays deployed. These use the content-hashed approach in pattern 8.
- Everything else requires removing the service before the specification is edited, or creating a new specification and migrating the interfaces to it. Enforcing that order is a workflow, and belongs to a system such as newtcon.
- Changing the VNI of a deployed service, for example, is not a frequent day-2 activity; it means the numbering was planned wrongly. No approach is built for it now. If one is created later, it will be one that serves other forms of the same problem too.

**Why this is the hard part**
- Other automation systems take the easy way out: they hand the device a fully rendered new configuration and expect it to apply the change in the least disruptive manner, as Junos does. SONiC does not have this feature.
- newtron's full reconcile can render a complete new configuration and replace the running one, but SONiC is not Junos. Reconcile can also repair only the differences on a switch in service. No promise is made that a reconcile is non-disruptive.

**State today**
- Leaving applied content-hashed objects and their bindings as they are after a specification edit is not yet implemented. Neither is the hash check in pattern 8; damage to an object is found today by comparing its rows with the expected ones.
- The copies a record keeps for cleanup do not yet act as the safeguard. Each time expected state is computed, the forward operations are replayed and look the values up again, so after a specification is edited the copy is rewritten and no longer holds the value that was deployed. When a specification is missing, its record is left out of that computation, so its opposite cannot run, and the switch is cleaned up by reconcile.
- The names of content-hashed objects that a record keeps are rewritten in the same way, so a refresh after an edit can leave the superseded object behind.
- A route policy is attached through its service's peer group, which is changed where it stands, so a change of route policy reaches every member of that peer group together.

## 8. The same pattern for the same class of problem

When several problems are forms of the same problem, newtron solves them with the same pattern. It does not build a separate mechanism for each.

The content-hashed object is the example:

- **The class of problem:** a shared definition, such as a filter, changes while services that use it are deployed. Filters change often.
- **What is wanted:** not every service instance is updated at once. A new service is at t0 and picks up the updated definition. Existing services, at t0+N, are not disrupted, and are refreshed on a timeline suited to their users' tolerance.
- **The pattern:** a service refers to the definition by its specification name. The object rendered on the switch carries a hash of its content in its name. A changed definition therefore renders an object with a new name, and old and new exist side by side. Deployed objects stay true to their content until the service that uses them is refreshed.
- **Checking a deployed object:** the hash of a deployed object can be recomputed from its contents. If it no longer matches the hash in the object's name, the object has been damaged, and the switch is marked as drifted. The reconcile that follows brings the object to what the specification says now.
- **Where it applies:** this is a choice of network design, which also involves the intended life-cycle behaviour and outcomes. It applies to filters. A filter has only a local effect, whereas a route policy can have a network-wide effect, so how a route-policy change is rolled out is a network design problem that is still being worked out; one option is a route policy per peer, with a refresh staged on all the interfaces and committed at once. QoS is left out for now: a deployed QoS policy follows the general rule in pattern 7, and can be made changeable per service instance in the future if the need for it arises.

Content-hashed objects and their content are not to be conflated with containers that have members, such as port channels and VLANs. All primitives can be driven independently for the purposes of testing. However, complex interactions between two different ways of realizing what is functionally the same thing are to be avoided. The content-hashed approach solves a complicated life-cycle problem.

A second example is bringing a switch to its intended state. Reconcile is the one pattern for it, whatever the cause: a new or replaced switch, an interrupted change, a hand edit, or an old saved configuration. Pattern 2 says when newtron resists change, and pattern 7 says which store a reconcile works from.

## 9. All change moves forward

There is no rollback. Going back to an earlier state is a roll forward: the reverse operations of the changes are run, in reverse order, from the current state to the earlier state the operator wants.

- Going back is not done by sending the device a rollback request, or by restoring a stored configuration.
- Every operation has an opposite that undoes exactly what it did. A roll forward is built from these. The one exception is the baseline, which is foundational: it has no opposite of its own, and the switch is rebuilt as a whole.
- Roll forward is owned by the higher-layer orchestrator, such as newtrun. newtron supplies the reverse operations.

## 10. Database only

newtron uses only SONiC's database: the interface that SONiC's own programs read and watch. It skips the intermediate layers.

- Every other layer can introduce errors, and may not support features that are available directly in the database.
- Nothing requires parsing switch configuration. The configuration and newtron's own records are data in the database.
- A temporary hack is sometimes required to move the business forward, and must be avoided at all costs if possible. The case is a SONiC program that does not yet take a setting from the database and reads a file somewhere instead.
- There are cases where the order of writes to the database matters, and that order is honoured. This is not black and white, which is why newtron development evolves with SONiC.
- A few actions are not configuration and have no database form, such as saving the configuration to disk or reloading it. Those go through the device's shell.

## 11. Testable at the primitive level

The system has to be testable at the level of its primitives. This is not only to test newtron: with newtrun, newtron is also usable as a platform for testing SONiC.

- Primitives accept values directly, without being tied to a specification.
- Only configurations newtron considers valid are tested. Testing anything else on SONiC is pointless.
- newtlab and newtrun were created so that testing runs against real SONiC. A mock is acceptable, but real SONiC is much better.

## 12. Greenfield

newtron keeps no compatibility with its own earlier versions.

The HTTP API is the one place with a provision for the future: its routes carry a version segment, and versioning might be needed one day. There is no hard rule on it today. newtron and newtcon change together. How the API should evolve will be tackled once there is a production-worthy core implementation of newtron.

## Rules that apply across the patterns

- A shared object lives as long as it has users: created with the first, removed with the last.
- When removing something would leave behind things that depend on it, the removal is refused, naming the dependents. Removing members by force will be explored later: for example, when deleting a container, recursing down to its non-shared members and deleting them.
- What can be data is never baked into code. Differences between platforms and SONiC releases are an example.

## Not foundation patterns

- Dry-run by default is a safeguard at the system's external-facing interfaces: to a user through the CLI, to other programs through the API, and any other. Seen from those interfaces, the system does a dry run unless the request carries an indication to execute. Code written for newtron keeps it that way. It is not a core thesis.
- "newtron keeps no notes", as the older documents put it, is a grand way of saying something that is a foundation pattern: deployed intent is stored in the network, where it is authoritative (pattern 7). Read literally it overstates, since newtron writes a log and `topology.json` when asked.

## What in this draft is Claude's and not Aldrin's

- The order of the patterns and their headings.
- Where each of the five additions of draft 25 is placed (patterns 2, 4, 8, 10 and the cross rules). The statements are Aldrin's, lightly edited for grammar.
- Placing the rule about opposites under pattern 9, and setting the rules about shared objects and "data never baked into code" apart under "Rules that apply across the patterns". The rules themselves are Aldrin's.
- "A switch that no longer holds what its records say is reconciled" in pattern 2, and the second example in pattern 8: Aldrin confirmed the goal but did not word it.
- The last bullet of pattern 10, taken from the project's documents.
- The sentence under pattern 12; Aldrin said only "keep greenfield as a conviction".
- The wording of the two forms of drift in pattern 2; the ruling on which are resisted is Aldrin's.
- Draft 26 replaced a sentence of Claude's in pattern 2 ("is put back to what it was") with Aldrin's statement of the operator's decision, and added his sentence on convergence at the head of pattern 7. Both are Aldrin's, lightly edited for grammar.
- Draft 27 changed the title, on Aldrin's word, from "What newtron is — strategic points" to "newtron foundation patterns". The file was renamed to match, and what was cited as "point N" is cited as "pattern N"; citing the items as "patterns" is Claude's reading of the title. No statement changed.
- Draft 28 added the sentence on a switch with no records to pattern 7 ("Two stores with two jobs"). The statement is Aldrin's, lightly edited for grammar; its place is Claude's.
