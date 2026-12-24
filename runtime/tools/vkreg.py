"""Reads the Vulkan registry (vk.xml) into plain Python data, and lays its structs out for two ABIs.

gen_vk.py, which writes the Vulkan bridge, stands on it. It reads only what the bridge needs: handles, structs and unions
with their members, commands with their parameters, the API constants, the core versions and the extensions.

The two ABIs:
  arm32  the guest, 32-bit ARM Android (AAPCS): pointers and size_t are 4 bytes, 64-bit types are 8-aligned, and
         non-dispatchable handles are uint64_t, since VK_USE_64_BIT_PTR_DEFINES is 0 there;
  arm64  the host, 64-bit (arm64 or x86-64 Android, or Linux): pointers and size_t are 8 bytes, and non-dispatchable
         handles are pointers to opaque structs, also 8 bytes.
ARM's EABI aligns 64-bit members to 8 bytes as the 64-bit ABIs do, so the two layouts of a struct differ only where it
holds a pointer, a size_t, a dispatchable handle or a function pointer, itself or in a struct inside it.
"""
import re
import xml.etree.ElementTree as ET

# Sizes and alignments of the C types the registry uses without defining them, the same on both ABIs.
SCALARS = {
    "void": (0, 1), "char": (1, 1), "float": (4, 4), "double": (8, 8),
    "uint8_t": (1, 1), "int8_t": (1, 1), "uint16_t": (2, 2), "int16_t": (2, 2),
    "uint32_t": (4, 4), "int32_t": (4, 4), "uint64_t": (8, 8), "int64_t": (8, 8), "int": (4, 4),
}
# What is as wide as a pointer, on each ABI.
POINTER = {"arm32": (4, 4), "arm64": (8, 8)}


class Member:
    """A struct member or a command parameter, with what the bridge needs to know of it."""

    def __init__(self, elem):
        # Its type's name without qualifiers, and its own name.
        self.type = elem.find("type").text
        self.name = elem.find("name").text
        # The C text around type and name, without the registry's comments: 'const ', '*', '* const*', '[4]', ':8'.
        parts = []
        for node in elem.iter():
            # A comment element's text is no part of the declaration.
            if node.tag == "comment":
                continue
            if node is not elem and node.text:
                parts.append(node.text)
            if node is not elem and node.tail:
                parts.append(node.tail)
        # The text before the first child element, 'const ' for one.
        if elem.text:
            parts.insert(0, elem.text)
        text = "".join(parts)
        # The declaration on one line, for the C types of the generated code.
        self.text = " ".join(text.split())
        # How many pointers deep: 'const char* const*' is 2.
        self.ptr = text.count("*")
        # Whether what it points at is const: an input, which the host only reads.
        self.const = text.strip().startswith("const")
        # Array dimensions, digits or an enum name ('[VK_UUID_SIZE]'), which the registry writes as an <enum> element.
        enum = elem.find("enum")
        dims = re.findall(r"\[(\w*)\]", text)
        if enum is not None:
            dims = [enum.text if d == "" or d == enum.text else d for d in dims] or [enum.text]
        self.dims = dims
        # A bit-field's width after the name (':8'), or 0.
        bits = re.search(r":\s*(\d+)", text.split(self.name, 1)[-1])
        self.bits = int(bits.group(1)) if bits else 0
        # The attributes that say how many elements a pointer has, whether it may be null, and the like.
        self.len = elem.get("len")
        self.altlen = elem.get("altlen")
        self.optional = elem.get("optional")
        # The one value an sType member may have.
        self.values = elem.get("values")
        # Set on members the specification lets an app leave dangling where they are not used.
        self.noautovalidity = elem.get("noautovalidity")


def for_vulkan(elem):
    """Whether an element is Vulkan's: newer registries also hold Vulkan SC's variants (api="vulkansc")."""
    api = elem.get("api")
    return api is None or "vulkan" in api.split(",")


class Registry:
    """The registry as dictionaries: handles, structs, commands, features (core versions) and extensions."""

    def __init__(self, path):
        root = ET.parse(path).getroot()
        self.handles = {}       # name -> "dispatchable" | "non-dispatchable"
        self.handle_alias = {}  # an extension's older name of a handle -> its name
        self.structs = {}       # name -> dict(members, union, returnedonly, extends)
        self.struct_alias = {}  # an extension's name of a struct that core took over -> core's name
        self.funcpointers = set()
        self.basetypes = {}     # name -> the C type under it, or None for an opaque platform type used by pointer
        self.enums = set()      # enum and bitmask types: 32-bit values
        self.bitmask64 = set()  # bitmasks of VkFlags64: 64-bit values
        self.constants = {}     # API constants by name (VK_UUID_SIZE ...)
        self.enum_values = {}   # each enumerant's name -> its text, for the spec versions of extensions
        self.commands = {}      # name -> dict(ret, params)
        self.command_alias = {} # an extension's name of a command that core took over -> core's name
        self.features = {}      # VK_VERSION_x_y -> (commands, types)
        self.extensions = {}    # name -> dict(type, platform, supported, commands, types, number, promotedto, version)
        self.sizes = {}         # (struct, abi) -> (size, align, offsets), worked out once
        for t in root.find("types"):
            # Comments between types, and Vulkan SC's own.
            if t.tag != "type" or not for_vulkan(t):
                continue
            cat = t.get("category")
            name = t.get("name") or (t.find("name").text if t.find("name") is not None else None)
            if cat == "handle":
                if t.get("alias"):
                    self.handle_alias[name] = t.get("alias")
                    continue
                # VK_DEFINE_HANDLE is a pointer in every ABI; VK_DEFINE_NON_DISPATCHABLE_HANDLE is 64 bits in every ABI.
                kind = t.find("type").text
                self.handles[name] = "dispatchable" if kind == "VK_DEFINE_HANDLE" else "non-dispatchable"
            elif cat in ("struct", "union"):
                if t.get("alias"):
                    self.struct_alias[name] = t.get("alias")
                    continue
                members = [Member(m) for m in t.findall("member") if for_vulkan(m)]
                self.structs[name] = {
                    "members": members, "union": cat == "union", "returnedonly": t.get("returnedonly") == "true",
                    # The structs whose pNext chain this one may be in.
                    "extends": (t.get("structextends") or "").split(",") if t.get("structextends") else [],
                }
            elif cat == "funcpointer":
                self.funcpointers.add(name)
            elif cat == "basetype":
                # VkDeviceSize is uint64_t; ANativeWindow and AHardwareBuffer have no type under them.
                under = t.find("type")
                self.basetypes[name] = under.text if under is not None else None
            elif cat == "enum":
                self.enums.add(name)
            elif cat == "bitmask":
                if t.get("alias"):
                    self.enums.add(name)
                    continue
                # VkFlags64 bitmasks (VkPipelineStageFlags2) are 64 bits wide.
                under = t.find("type").text
                (self.bitmask64 if under == "VkFlags64" else self.enums).add(name)
            elif cat is None and t.get("requires") and name:
                # Platform types (ANativeWindow, AHardwareBuffer) and size_t, from the headers the registry includes.
                if name == "size_t":
                    self.basetypes[name] = "size_t"
                elif name not in SCALARS:
                    self.basetypes.setdefault(name, None)
        for e in root.findall("enums"):
            if e.get("name") == "API Constants":
                for c in e.findall("enum"):
                    if c.get("value"):
                        # '(~0U)', '256', '1000.0F': the numbers among them are what array sizes need.
                        v = c.get("value").replace("U", "").replace("L", "").replace("F", "").strip("()")
                        try:
                            self.constants[c.get("name")] = int(v, 0)
                        except ValueError:
                            pass
        for c in root.find("commands"):
            if not for_vulkan(c):
                continue
            if c.get("alias"):
                self.command_alias[c.get("name")] = c.get("alias")
                continue
            proto = c.find("proto")
            name = proto.find("name").text
            params = [Member(p) for p in c.findall("param") if for_vulkan(p)]
            self.commands[name] = {"ret": proto.find("type").text, "params": params}
        for f in root.findall("feature"):
            if not for_vulkan(f):
                continue
            cmds, types = [], []
            for r in f.findall("require"):
                if not for_vulkan(r):
                    continue
                cmds += [x.get("name") for x in r.findall("command")]
                types += [x.get("name") for x in r.findall("type")]
            self.features[f.get("name")] = (cmds, types)
        for x in root.find("extensions"):
            cmds, types, version = [], [], 0
            for r in x.findall("require"):
                if not for_vulkan(r):
                    continue
                cmds += [c.get("name") for c in r.findall("command")]
                types += [t.get("name") for t in r.findall("type")]
                # The revision of the extension this registry describes: <enum name="VK_X_SPEC_VERSION" value="3"/>.
                for e in r.findall("enum"):
                    if e.get("name", "").endswith("_SPEC_VERSION") and (e.get("value") or "").isdigit():
                        version = int(e.get("value"))
            self.extensions[x.get("name")] = {
                "type": x.get("type"), "platform": x.get("platform"), "supported": x.get("supported"),
                "commands": cmds, "types": types, "number": int(x.get("number")),
                "promotedto": x.get("promotedto"), "version": version,
            }

    # ---- names: an alias is the same thing under another name
    def struct(self, name):
        """The struct of a name or of its alias; None when it is no struct."""
        return self.structs.get(self.struct_alias.get(name, name))

    def real_struct_name(self, name):
        return self.struct_alias.get(name, name)

    def command(self, name):
        return self.commands.get(self.command_alias.get(name, name))

    def handle_kind(self, name):
        return self.handles.get(self.handle_alias.get(name, name))

    def supported(self, ext):
        """Whether an extension is one Vulkan has (not disabled, not Vulkan SC's alone)."""
        s = self.extensions[ext]["supported"]
        return bool(s) and "vulkan" in s.split(",")

    # ---- layout
    def type_layout(self, tname, abi):
        """(size, align) of one value of the named type, not through a pointer."""
        if tname in SCALARS:
            return SCALARS[tname]
        if tname == "size_t":
            return POINTER[abi]
        kind = self.handle_kind(tname)
        if kind == "dispatchable":
            return POINTER[abi]
        if kind == "non-dispatchable":
            # uint64_t on 32-bit (8-aligned on ARM's EABI), a pointer on 64-bit: 8 bytes either way.
            return (8, 8)
        if tname in self.funcpointers:
            return POINTER[abi]
        if tname in self.bitmask64:
            return (8, 8)
        if tname in self.enums:
            return (4, 4)
        if tname in self.basetypes:
            under = self.basetypes[tname]
            # An opaque platform type is only ever used through a pointer.
            if under is None or under == "size_t":
                return POINTER[abi]
            return self.type_layout(under, abi)
        if self.struct(tname) is not None:
            size, align, _ = self.struct_layout(tname, abi)
            return (size, align)
        # A flags type the registry names in a member before its definition.
        if tname.startswith("Vk") and (tname.endswith("Flags") or tname.endswith("FlagBits")):
            return (4, 4)
        raise KeyError(tname)

    def member_layout(self, m, abi):
        """(size, align) of a member, arrays and pointers included."""
        if m.ptr:
            return POINTER[abi]
        size, align = self.type_layout(m.type, abi)
        n = 1
        for d in m.dims:
            n *= int(d) if d.isdigit() else self.constants[d]
        return size * n, align

    def struct_layout(self, name, abi):
        """(size, align, [offset of each member]) as the C compiler of that ABI lays the struct out."""
        name = self.real_struct_name(name)
        key = (name, abi)
        if key in self.sizes:
            return self.sizes[key]
        s = self.structs[name]
        offsets, off, align = [], 0, 1
        # Bits left in the current 32-bit unit of bit-fields.
        bit_unit_left = 0
        for m in s["members"]:
            size, a = self.member_layout(m, abi)
            align = max(align, a)
            if s["union"]:
                # Every member of a union at its start; the union as large as its largest.
                offsets.append(0)
                off = max(off, size)
                continue
            if m.bits:
                # Bit-fields of uint32_t packed into 32-bit units (VkAccelerationStructureInstanceKHR): the same on both.
                if bit_unit_left >= m.bits:
                    offsets.append(off - 4)
                    bit_unit_left -= m.bits
                    continue
                off = (off + 3) // 4 * 4
                offsets.append(off)
                off += 4
                bit_unit_left = 32 - m.bits
                continue
            bit_unit_left = 0
            off = (off + a - 1) // a * a
            offsets.append(off)
            off += size
        # The size rounded up to the alignment, as an array of the struct needs.
        size = (off + align - 1) // align * align
        self.sizes[key] = (size, align, offsets)
        return self.sizes[key]

    # ---- what a value needs on its way between the two
    def needs_translation(self, tname, seen=None):
        """Whether a value of this type (not through a pointer) holds anything the guest and the host see differently: a
        pointer, a size_t, a dispatchable handle or a function pointer, here or in a struct inside it."""
        seen = seen or set()
        # A struct that holds itself through a pointer has its answer from that pointer already.
        if tname in seen:
            return False
        seen.add(tname)
        if tname == "size_t" or tname in self.funcpointers or self.handle_kind(tname) == "dispatchable":
            return True
        # An opaque platform type (a window) is a host object behind a guest handle.
        if self.basetypes.get(tname, "x") is None:
            return True
        s = self.struct(tname)
        if s is None:
            return False
        for m in s["members"]:
            if m.ptr or self.needs_translation(m.type, seen):
                return True
        return False
