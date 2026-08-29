# Groups are bare, role nodes carry a prefix

A path segment in the group tree has to say what the node **is**: warrant treats
a role bundle as a leaf that carries grants and members, and a group as a
container, and the two are checked differently — a node may not hang beneath a
role, and a group's name must be unique across the whole tree while a role's
need not be. Reading the kind off the node itself is what makes those rules
checkable rather than conventions somebody remembers.

The internal service spelled both kinds: `/g:acme/g:web/r:developer`. Warrant
spells only the exceptional one:

```
/acme/web/role-developer
```

Groups are the overwhelming majority of nodes and the ordinary case, so paying
two characters per segment to mark them said nothing. Worse, it made every path
in the tree unreadable in exactly the places a path is read aloud — an approval
screen, a commit trailer, an error message — and it collided with the way the
same paths are written everywhere else in a Keycloak realm.

The cost of the change is that the group prefix is now empty, so a node's kind is
decided by the *absence* of `role-`: creating a group named `role-something`
makes it a role node, and the surprise arrives later, when warrant refuses to
hang anything beneath it. Nothing rejects the name at creation time. That is
accepted rather than defended — the notation *is* the declaration, so a name
that says "role" naming a group is a contradiction the tree has no way to hold
— and it buys back paths anyone can read without knowing warrant's conventions.

`NodeGroupPrefix` survives as an empty constant rather than being deleted, so
"what marks a node" still has exactly one home in the code.
