#!/usr/bin/env python3
"""Checks the Vulkan bridge's generator (gen_vk.py, vkreg.py) on a registry of its own, small enough to know every answer:
the layouts of both ABIs, what needs converting, and the code written for each kind of member and parameter. The
layouts of the real registry are checked by the compilers themselves when the runtime is built (build.sh).

  python3 -I runtime/tools/gen_vk_test.py

Prints ALL CHECKS PASSED, or what failed. With VK_XML naming the pinned registry and VK_INCLUDE the folder of the NDK's
vulkan/ headers, it also generates the whole bridge from them and checks that nothing was left out.
"""
import os
import sys
import tempfile

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import gen_vk  # noqa: E402
from vkreg import Registry  # noqa: E402

failures = 0
checks = 0


def check(ok, what):
    global failures, checks
    checks += 1
    if not ok:
        failures += 1
        print(f"FAIL {what}")


# A registry with one of each thing the generator meets: dispatchable and other handles, a size_t, a pointer to an array
# of plain structs counted by a member, a pointer to a struct that is read only where it is used, a struct that differs
# without a pointer, an answer with a pNext chain, an object named by type and handle, a float argument, a 64-bit answer,
# a command that waits, and an extension's command.
REGISTRY = """<?xml version="1.0" encoding="UTF-8"?>
<registry>
  <types>
    <type requires="vk_platform" name="uint32_t"/>
    <type requires="vk_platform" name="uint64_t"/>
    <type requires="vk_platform" name="size_t"/>
    <type requires="vk_platform" name="float"/>
    <type category="basetype">typedef <type>uint32_t</type> <name>VkFlags</name>;</type>
    <type category="basetype">typedef <type>uint32_t</type> <name>VkBool32</name>;</type>
    <type category="basetype">typedef <type>uint64_t</type> <name>VkDeviceSize</name>;</type>
    <type category="basetype">typedef <type>uint64_t</type> <name>VkDeviceAddress</name>;</type>
    <type category="handle"><type>VK_DEFINE_HANDLE</type>(<name>VkInstance</name>)</type>
    <type category="handle"><type>VK_DEFINE_HANDLE</type>(<name>VkDevice</name>)</type>
    <type category="handle"><type>VK_DEFINE_HANDLE</type>(<name>VkQueue</name>)</type>
    <type category="handle"><type>VK_DEFINE_HANDLE</type>(<name>VkCommandBuffer</name>)</type>
    <type category="handle"><type>VK_DEFINE_NON_DISPATCHABLE_HANDLE</type>(<name>VkBuffer</name>)</type>
    <type name="VkStructureType" category="enum"/>
    <type name="VkResult" category="enum"/>
    <type name="VkObjectType" category="enum"/>
    <type category="struct" name="VkPart">
      <member><type>uint32_t</type> <name>a</name></member>
      <member><type>VkDeviceSize</type> <name>b</name></member>
    </type>
    <type category="struct" name="VkThingInfo">
      <member values="VK_STRUCTURE_TYPE_THING_INFO"><type>VkStructureType</type> <name>sType</name></member>
      <member>const <type>void</type>* <name>pNext</name></member>
      <member><type>size_t</type> <name>size</name></member>
      <member optional="true"><type>uint32_t</type> <name>count</name></member>
      <member len="count">const <type>VkPart</type>* <name>pParts</name></member>
      <member noautovalidity="true" len="count">const <type>uint32_t</type>* <name>pIgnored</name></member>
      <member noautovalidity="true">const <type>VkObjName</type>* <name>pName</name></member>
    </type>
    <type category="struct" name="VkLimits" returnedonly="true">
      <member><type>uint32_t</type> <name>x</name></member>
      <member><type>size_t</type> <name>alignment</name></member>
      <member><type>VkDeviceSize</type> <name>y</name></member>
    </type>
    <type category="struct" name="VkProps" returnedonly="true">
      <member><type>uint32_t</type> <name>apiVersion</name></member>
      <member><type>VkLimits</type> <name>limits</name></member>
    </type>
    <type category="struct" name="VkProps2" returnedonly="true">
      <member values="VK_STRUCTURE_TYPE_PROPS_2"><type>VkStructureType</type> <name>sType</name></member>
      <member><type>void</type>* <name>pNext</name></member>
      <member><type>VkProps</type> <name>props</name></member>
    </type>
    <type category="struct" name="VkPropsMore" returnedonly="true" structextends="VkProps2">
      <member values="VK_STRUCTURE_TYPE_PROPS_MORE"><type>VkStructureType</type> <name>sType</name></member>
      <member><type>void</type>* <name>pNext</name></member>
      <member><type>VkDeviceSize</type> <name>z</name></member>
    </type>
    <type category="struct" name="VkObjName">
      <member values="VK_STRUCTURE_TYPE_OBJ_NAME"><type>VkStructureType</type> <name>sType</name></member>
      <member>const <type>void</type>* <name>pNext</name></member>
      <member><type>VkObjectType</type> <name>objectType</name></member>
      <member><type>uint64_t</type> <name>objectHandle</name></member>
    </type>
  </types>
  <enums name="API Constants"/>
  <commands>
    <command><proto><type>VkResult</type> <name>vkCreateThing</name></proto>
      <param><type>VkDevice</type> <name>device</name></param>
      <param>const <type>VkThingInfo</type>* <name>pInfo</name></param>
      <param><type>VkBuffer</type>* <name>pBuffer</name></param></command>
    <command><proto><type>void</type> <name>vkCmdFill</name></proto>
      <param><type>VkCommandBuffer</type> <name>commandBuffer</name></param>
      <param><type>VkBuffer</type> <name>buffer</name></param>
      <param><type>VkDeviceSize</type> <name>offset</name></param>
      <param><type>float</type> <name>value</name></param></command>
    <command><proto><type>void</type> <name>vkGetProps2</name></proto>
      <param><type>VkInstance</type> <name>instance</name></param>
      <param><type>VkProps2</type>* <name>pProps</name></param></command>
    <command><proto><type>VkDeviceAddress</type> <name>vkGetAddress</name></proto>
      <param><type>VkDevice</type> <name>device</name></param>
      <param><type>VkBuffer</type> <name>buffer</name></param></command>
    <command><proto><type>VkResult</type> <name>vkQueueWaitIdle</name></proto>
      <param><type>VkQueue</type> <name>queue</name></param></command>
    <command><proto><type>VkResult</type> <name>vkSetName</name></proto>
      <param><type>VkDevice</type> <name>device</name></param>
      <param>const <type>VkObjName</type>* <name>pInfo</name></param></command>
    <command><proto><type>void</type> <name>vkSetPrivate</name></proto>
      <param><type>VkDevice</type> <name>device</name></param>
      <param><type>VkObjectType</type> <name>objectType</name></param>
      <param><type>uint64_t</type> <name>objectHandle</name></param>
      <param><type>uint32_t</type> <name>data</name></param></command>
    <command><proto><type>void</type> <name>vkTestExtThing</name></proto>
      <param><type>VkDevice</type> <name>device</name></param></command>
  </commands>
  <feature api="vulkan" name="VK_VERSION_1_0" number="1.0">
    <require>
      <command name="vkCreateThing"/><command name="vkCmdFill"/><command name="vkGetProps2"/><command name="vkGetAddress"/>
      <command name="vkQueueWaitIdle"/><command name="vkSetName"/><command name="vkSetPrivate"/>
      <type name="VkPropsMore"/>
    </require>
  </feature>
  <feature api="vulkan" name="VK_VERSION_1_1" number="1.1"/>
  <feature api="vulkan" name="VK_VERSION_1_2" number="1.2"/>
  <feature api="vulkan" name="VK_VERSION_1_3" number="1.3"/>
  <extensions>
    <extension name="VK_TEST_ext" number="999" type="device" supported="vulkan">
      <require>
        <enum value="3" name="VK_TEST_EXT_SPEC_VERSION"/>
        <command name="vkTestExtThing"/>
      </require>
    </extension>
  </extensions>
</registry>
"""

# The host's header has every struct and command of it, and the extension.
HEADER = "\n".join([f"typedef struct {s} {{ int x; }} {s};" for s in
                    ("VkPart", "VkThingInfo", "VkLimits", "VkProps", "VkProps2", "VkPropsMore", "VkObjName")] +
                   [f"typedef void (*PFN_{c})(void);" for c in
                    ("vkCreateThing", "vkCmdFill", "vkGetProps2", "vkGetAddress", "vkQueueWaitIdle", "vkSetName", "vkSetPrivate", "vkTestExtThing")] +
                   ["#define VK_TEST_EXT_SPEC_VERSION 3"])


def main():
    with tempfile.TemporaryDirectory() as tmp:
        xml = os.path.join(tmp, "vk.xml")
        with open(xml, "w") as f:
            f.write(REGISTRY)
        os.makedirs(os.path.join(tmp, "include", "vulkan"))
        with open(os.path.join(tmp, "include", "vulkan", "vulkan_core.h"), "w") as f:
            f.write(HEADER)
        with open(os.path.join(tmp, "include", "vulkan", "vulkan_android.h"), "w") as f:
            f.write("")
        reg = Registry(xml)
        # ---- the registry and the layouts
        m = reg.structs["VkThingInfo"]["members"]
        check(m[1].ptr == 1 and m[1].const and m[4].len == "count" and m[5].noautovalidity, "members read with their pointers and lengths")
        check(reg.struct_layout("VkThingInfo", "arm32") == (28, 4, [0, 4, 8, 12, 16, 20, 24]), "VkThingInfo in the guest: " + str(reg.struct_layout("VkThingInfo", "arm32")))
        check(reg.struct_layout("VkThingInfo", "arm64") == (56, 8, [0, 8, 16, 24, 32, 40, 48]), "VkThingInfo on the host: " + str(reg.struct_layout("VkThingInfo", "arm64")))
        check(reg.struct_layout("VkLimits", "arm32") == (16, 8, [0, 4, 8]), "a size_t moves what is after it in the guest")
        check(reg.struct_layout("VkLimits", "arm64") == (24, 8, [0, 8, 16]), "and on the host")
        check(reg.struct_layout("VkPart", "arm32") == reg.struct_layout("VkPart", "arm64") == (16, 8, [0, 8]),
              "a 64-bit member 8-aligned on both, as ARM's EABI aligns it")
        check(not reg.needs_translation("VkPart") and reg.needs_translation("VkLimits") and reg.needs_translation("VkProps"),
              "what needs converting: a size_t, also inside another struct; plain numbers do not")
        # ---- the generator, with its lists of hand-written things made to fit this registry
        gen_vk.PROFILE = ["VK_TEST_ext"]
        gen_vk.DEBUG, gen_vk.NOT_OFFERED, gen_vk.EXPORTED_EXTENSIONS = [], {}, set()
        gen_vk.GUEST, gen_vk.HAND = set(), {"vkGetAddress"}
        gen_vk.AFTER = {"vkCmdFill": "vk_after_fill"}
        gen_vk.FIXUPS, gen_vk.POST_IN, gen_vk.OFFSETS = {"VkProps"}, {"VkObjName"}, {"VkProps"}
        gen_vk.WAITS = {"vkQueueWaitIdle"}
        gen_vk.WHEN = {("VkThingInfo", "pName")}
        out = os.path.join(tmp, "out")
        report = gen_vk.generate(xml, os.path.join(tmp, "include"), out)
        thunks = open(os.path.join(out, "vk_thunks.cpp")).read()
        header = open(os.path.join(out, "vk_convert.h")).read()
        stubs = open(os.path.join(out, "vk_stubs.S")).read()
        names = open(os.path.join(out, "vk_names.h")).read()
        layout32 = open(os.path.join(out, "vk_layout_arm32.c")).read()
        check(report[0].startswith("scope: 8 commands") and "1 extensions" in report[0], "the scope: " + report[0])
        check("h->size = rd32(p + 8);" in thunks, "a size_t member read as 32 bits")
        check("h->pParts = static_cast<decltype(h->pParts)>(c.ptr_in(rd32(p + 16), std::uint64_t{rd32(p + 12)} * sizeof *h->pParts));" in thunks,
              "an array of plain structs used in place, with its size for a struct that a dangling pointer led to")
        when = "    h->pName = used_VkThingInfo_pName(c, h) ? c.array_in_checked<VkObjName>(rd32(p + 24), 1, 24, &in_VkObjName) : nullptr;"
        check(when in thunks and thunks.find(when) > thunks.find("h->pIgnored = "), "a member read only where it is used, after the others")
        check("bool used_VkThingInfo_pName(VkCtx& c, const VkThingInfo* h);" in header, "and what says so, written by hand")
        check('    if (!c.in_memory(g, 8, "a struct of a pNext chain")) return nullptr;' in thunks
              and '    case VK_STRUCTURE_TYPE_PROPS_MORE: { if (!c.in_memory(g, 16, "a struct of a pNext chain")) return nullptr; '
                  "auto* x = c.alloc<VkPropsMore>(1); in_VkPropsMore(c, g, x); return x; }" in thunks,
              "a struct of a chain read only where the guest has it")
        check(thunks.count("    const VkChainLevel level{c};\n    if (level.too_deep()) return nullptr;") == 2,
              "chains read no deeper than VkChainLevel lets them")
        check("h->pIgnored = static_cast<decltype(h->pIgnored)>(c.ptr_checked(rd32(p + 20), std::uint64_t{rd32(p + 12)} * sizeof *h->pIgnored));" in thunks,
              "a pointer the app may leave dangling read only where it has memory, as many bytes as its count says")
        check("h->pNext = reinterpret_cast<decltype(h->pNext)>(const_cast<void*>(chain_in(c, rd32(p + 4))));" in thunks, "a chain in")
        check("void out_VkProps2(" in thunks and "void out_VkThingInfo(" not in thunks and "void prep_VkThingInfo(" not in thunks,
              "answers have prep_ and out_, structs only given do not")
        check("case VK_STRUCTURE_TYPE_PROPS_MORE: out_VkPropsMore(c, g, reinterpret_cast<const VkPropsMore*>(b)); break;" in thunks,
              "a struct of an answer's chain written back")
        check("    wr32(p + 4, static_cast<std::uint32_t>(h->alignment));" in thunks, "a size_t written back as 32 bits")
        check("    fix_VkProps(c, g);" in thunks and "void fix_VkProps(VkCtx& c, std::uint32_t g);" in header, "a fixup after its struct is written back")
        check("    post_in_VkObjName(c, g, h);" in thunks, "a struct finished by hand after its converter")
        check("    h->objectHandle = c.object_in(rd32(p + 8), h->objectHandle);" in thunks, "an object named by type and handle, in a struct")
        check("    a2 = c.object_in(static_cast<std::uint32_t>(a1), a2);" in thunks, "and as arguments")
        check("    float a3 = as_float(w.u32());" in thunks, "a float from a core register")
        check("const std::uint64_t a2_bits = w.u64();" in thunks, "a 64-bit argument from an aligned pair of words")
        check("    vk_after_fill(c, result);" in thunks, "a hand-written function after the driver's")
        check("register_host_fn(0x205000, &vk_vkQueueWaitIdle);" in thunks, "a command that waits gets the first reentrant number")
        check("register_host_fn(0x108001, &vk_vkCmdFill);" in thunks and "register_host_fn(0x108003, &vk_hand_vkGetAddress);" in thunks,
              "the others simple numbers by their place, a hand-written one its own function")
        check("    if (g2 && a2_one) wr64(c.at(g2), reinterpret_cast<std::uint64_t>(a2_one));" not in thunks, "no such line is expected (sanity)")
        check("vktrap vkCmdFill, 0x108001, global" in stubs and "vktrap vkTestExtThing, 0x108007, hidden" in stubs,
              "core's stubs exported, an extension's kept to the library")
        check("bne arm32_vk_deliver" in stubs and "arm32_vk_pending - (1b + 8)" in stubs, "each stub hands waiting messages over")
        order = [line.split('"')[1] for line in names.splitlines() if line.startswith('    {"')]
        check(order == sorted(order, key=lambda n: n.encode()) and len(order) == 8, "the guest's names sorted as strcmp sorts them")
        check('{"VK_TEST_ext", true, 3, true},' in thunks, "the extension, with its kind and revision")
        check("constexpr std::uint32_t kGuestOffset_VkProps_limits = 8;" in header, "a guest offset for the hand-written part")
        check('_Static_assert(offsetof(VkThingInfo, pParts) == 16, "VkThingInfo.pParts");' in layout32, "the layout checks for the compiler")
        # A member named to be read where it is used that the scope does not have stops the generator.
        gen_vk.WHEN = {("VkThingInfo", "pNone")}
        try:
            gen_vk.generate(xml, os.path.join(tmp, "include"), os.path.join(tmp, "again"))
            stopped = False
        except SystemExit as e:
            stopped = "VkThingInfo" in str(e)
        check(stopped, "a member of WHEN that is not there")
    # ---- the real registry, when it is given
    xml, include = os.environ.get("VK_XML"), os.environ.get("VK_INCLUDE")
    if xml and include:
        import importlib
        importlib.reload(gen_vk)
        with tempfile.TemporaryDirectory() as tmp:
            report = gen_vk.generate(xml, include, tmp)
            counts = {line.split(":")[0]: line for line in report}
            check("0 the generator could not write" in counts["commands"], counts["commands"])
            check("0 as inputs, 0 as outputs" in counts["structs not converted whole"], counts["structs not converted whole"])
            # What the app is told of the device is changed where each struct of it is written back, the core's structs
            # of 1.1 and 1.3 as their extensions' are.
            thunks = open(os.path.join(tmp, "vk_thunks.cpp")).read()
            for s in sorted(gen_vk.FIXUPS):
                check(f"fix_{s}(c, g" in thunks, f"{s} is changed where it is written back")
            print("real registry: " + "; ".join(report[:3]))
    print(f"{checks} checks")
    print("ALL CHECKS PASSED" if failures == 0 else f"{failures} CHECKS FAILED")
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())
