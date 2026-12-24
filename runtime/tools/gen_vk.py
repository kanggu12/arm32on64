#!/usr/bin/env python3
"""Generates the Vulkan bridge from the Vulkan registry, as gen_gl.py generates the OpenGL ES one from the NDK's headers.

  gen_vk.py <vk.xml> <folder with vulkan/vulkan_core.h> <output folder>

The registry is a pinned vk.xml of Khronos (build.sh fetches it): the NDK's own copy is older than the NDK's header. The
header, the one the runtime is built with, decides what is there: a command or a struct the registry has and the header
lacks is left out.

The scope: Vulkan 1.0 to 1.3, the extensions of Android's Vulkan profiles (baseline 2021 and 2022, the Android 15 and 16
minimums) that the registry has, the extensions core took over in 1.1 to 1.3, and the two debug extensions.

Writes into the output folder:
  vk_stubs.S        guest: a stub for each command, which traps to the host with its number and, once back, hands over the
                    debug messages that came meanwhile (arm32_vk_deliver); for the guest's libvulkan.so
  vk_names.h        guest: the commands by name, sorted, for vkGetInstanceProcAddr and vkGetDeviceProcAddr (guest/vulkan.c)
  vk_convert.h      host: the dispatch table, the converters' declarations, the guest's sizes of the structs, the hooks
                    the hand-written part (src/vk_bridge.cpp) has to have
  vk_thunks.cpp     host: the converters, the pNext chains, a thunk for each command that is not written by hand, the
                    table loader, the extensions offered and the registration of every host function
  vk_layout_arm32.c and vk_layout_arm64.c
                    a static assertion for each member's offset and each struct's size and alignment, as this generator
                    lays the structs out; compiled for each ABI by the NDK's own compiler, they fail where it differs
  vk_report.txt     what was generated and what was left to the hand-written part

Converters, for each struct whose two layouts differ or that holds anything to translate:
  in_T    guest struct -> host struct, deep: pointers to structs and arrays of structs are converted into scratch memory
          that lives until the call returns
  prep_T  an output struct before the call: its sType and a host pNext chain that mirrors the guest's
  out_T   host struct -> guest struct after the call, its pNext chain included
A struct with nothing to translate (the same layout, no pointer, size_t, dispatchable handle or function pointer) is
passed in place, in the guest's own memory.
"""
import os
import re
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from vkreg import Registry  # noqa: E402

# Host numbers (src/thread.h): a block of each kind that no other bridge uses. Commands that can wait get reentrant
# numbers, the rest simple ones.
SIMPLE_BASE = 0x108000
REENTRANT_BASE = 0x205000
# Three calls of the guest's own libvulkan.so: whether the host has a command (vkGetInstanceProcAddr and
# vkGetDeviceProcAddr), where the library's word for waiting messages is (its constructor), and the delivery of those
# messages to the app's callbacks, which runs guest code and so is reentrant.
PRESENT = SIMPLE_BASE + 0xFF0
LOADED = SIMPLE_BASE + 0xFF1
DELIVER = REENTRANT_BASE + 0xFF0

CORE = ["VK_VERSION_1_0", "VK_VERSION_1_1", "VK_VERSION_1_2", "VK_VERSION_1_3"]
# The extensions Android's Vulkan profiles name (Khronos' Vulkan-Profiles, VP_ANDROID_baseline_2021 and _2022 and the
# Android 15 and 16 minimums), as far as the pinned registry has them. A new one is a line here once it is tested.
PROFILE = [
    "VK_ANDROID_external_memory_android_hardware_buffer", "VK_EXT_4444_formats", "VK_EXT_custom_border_color",
    "VK_EXT_device_memory_report", "VK_EXT_index_type_uint8", "VK_EXT_line_rasterization", "VK_EXT_load_store_op_none",
    "VK_EXT_primitive_topology_list_restart", "VK_EXT_provoking_vertex", "VK_EXT_queue_family_foreign",
    "VK_EXT_scalar_block_layout", "VK_EXT_shader_stencil_export", "VK_EXT_swapchain_colorspace",
    "VK_EXT_transform_feedback", "VK_GOOGLE_display_timing", "VK_GOOGLE_surfaceless_query", "VK_KHR_16bit_storage",
    "VK_KHR_8bit_storage", "VK_KHR_android_surface", "VK_KHR_create_renderpass2", "VK_KHR_dedicated_allocation",
    "VK_KHR_descriptor_update_template", "VK_KHR_driver_properties", "VK_KHR_external_fence",
    "VK_KHR_external_fence_capabilities", "VK_KHR_external_fence_fd", "VK_KHR_external_memory",
    "VK_KHR_external_memory_capabilities", "VK_KHR_external_semaphore", "VK_KHR_external_semaphore_capabilities",
    "VK_KHR_external_semaphore_fd", "VK_KHR_get_memory_requirements2", "VK_KHR_get_physical_device_properties2",
    "VK_KHR_get_surface_capabilities2", "VK_KHR_incremental_present", "VK_KHR_maintenance1",
    "VK_KHR_sampler_mirror_clamp_to_edge", "VK_KHR_shader_float16_int8", "VK_KHR_shader_subgroup_uniform_control_flow",
    "VK_KHR_storage_buffer_storage_class", "VK_KHR_surface", "VK_KHR_swapchain", "VK_KHR_swapchain_mutable_format",
    "VK_KHR_variable_pointers",
]
# The debug extensions, which an app may ask for and a layer or the loader offers.
DEBUG = ["VK_EXT_debug_utils", "VK_EXT_debug_report"]
# In the scope, and still not offered to the app (src/vk_bridge.cpp leaves them out of the lists and their commands
# answer that they are not there): why, for the report.
NOT_OFFERED = {
    "VK_ANDROID_external_memory_android_hardware_buffer": "the guest has no AHardwareBuffer to give or take",
    "VK_EXT_device_memory_report": "a callback from inside the driver's allocations, for profilers",
}

# Written in the guest's libvulkan.so itself (guest/vulkan.c): no stub, no thunk.
GUEST = {"vkGetInstanceProcAddr", "vkGetDeviceProcAddr"}
# Written by hand in src/vk_bridge.cpp, as vk_hand_<name>.
HAND = {
    # Extensions and layers filtered, the dispatch tables made, the versions capped.
    "vkCreateInstance", "vkDestroyInstance", "vkCreateDevice", "vkDestroyDevice", "vkEnumerateInstanceVersion",
    "vkEnumerateInstanceExtensionProperties", "vkEnumerateDeviceExtensionProperties",
    "vkEnumerateInstanceLayerProperties", "vkEnumerateDeviceLayerProperties",
    # Device memory, whose mappings are lent to the guest.
    "vkAllocateMemory", "vkFreeMemory", "vkMapMemory", "vkUnmapMemory",
    # Command buffers belong to their pool, and their handles go with it.
    "vkAllocateCommandBuffers", "vkDestroyCommandPool",
    # One handle for each queue, whatever the driver gives.
    "vkGetDeviceQueue", "vkGetDeviceQueue2",
    # The window behind the app's handle.
    "vkCreateAndroidSurfaceKHR",
    # Callbacks into the app's code.
    "vkCreateDebugUtilsMessengerEXT", "vkDestroyDebugUtilsMessengerEXT", "vkCreateDebugReportCallbackEXT",
    "vkDestroyDebugReportCallbackEXT",
}
# Generated, with a hand-written function called after the driver's: what the runtime does at each frame shown.
AFTER = {"vkQueuePresentKHR": "vk_after_present"}
# Structs the hand-written part changes in the guest's memory once the driver's answer is there (fix_<name>): the
# versions and the memory sizes an app is told.
FIXUPS = {"VkPhysicalDeviceProperties", "VkPhysicalDeviceMemoryProperties", "VkPhysicalDeviceMaintenance3Properties",
          "VkPhysicalDeviceVulkan11Properties", "VkPhysicalDeviceMaintenance4Properties", "VkPhysicalDeviceVulkan13Properties"}
# Structs the hand-written part finishes after their converter (post_in_<name>): the app's callback and its user data
# go together.
POST_IN = {"VkDebugUtilsMessengerCreateInfoEXT", "VkDebugReportCallbackCreateInfoEXT"}
# Pointers that the specification has an app set only where something else says that they are used, and lets it leave
# dangling otherwise: read after the struct's other members, and only where the hand-written used_<struct>_<member> says
# that they are used; null to the driver otherwise. A primary command buffer's inheritance, the tessellation state of a
# pipeline without tessellation shaders, the states of a pipeline that rasterizes nothing.
WHEN = {("VkCommandBufferBeginInfo", "pInheritanceInfo"), ("VkGraphicsPipelineCreateInfo", "pTessellationState"),
        ("VkGraphicsPipelineCreateInfo", "pViewportState"), ("VkGraphicsPipelineCreateInfo", "pMultisampleState"),
        ("VkGraphicsPipelineCreateInfo", "pDepthStencilState"), ("VkGraphicsPipelineCreateInfo", "pColorBlendState")}
# Structs whose members the hand-written part reads or writes in the guest's memory itself: their guest offsets
# (kGuestOffset_<struct>_<member>).
OFFSETS = FIXUPS | POST_IN | {"VkDebugUtilsMessengerCallbackDataEXT", "VkDebugUtilsLabelEXT", "VkDebugUtilsObjectNameInfoEXT",
                              "VkCommandBufferAllocateInfo", "VkMemoryAllocateInfo", "VkAndroidSurfaceCreateInfoKHR"}
# Members the generator cannot convert by itself: a hand-written hook gives the host value (hook_<struct>_<member>).
HOOKED_MEMBER_TYPES = {"PFN_vkAllocationFunction", "PFN_vkReallocationFunction", "PFN_vkFreeFunction",
                       "PFN_vkInternalAllocationNotification", "PFN_vkInternalFreeNotification",
                       "PFN_vkDebugReportCallbackEXT", "PFN_vkDebugUtilsMessengerCallbackEXT",
                       "PFN_vkDeviceMemoryReportCallbackEXT", "ANativeWindow", "AHardwareBuffer"}
# Calls that can wait or take long (pipelines are compiled there, the GPU is waited for): reentrant, as WAITS in
# gen_gl.py, so that a garbage collector does not stall behind the GPU.
WAITS = {
    "vkCreateInstance", "vkCreateDevice", "vkAllocateMemory", "vkQueueSubmit", "vkQueueSubmit2", "vkQueueSubmit2KHR",
    "vkQueueBindSparse", "vkQueueWaitIdle", "vkDeviceWaitIdle", "vkWaitForFences", "vkWaitSemaphores",
    "vkWaitSemaphoresKHR", "vkGetQueryPoolResults", "vkAcquireNextImageKHR", "vkAcquireNextImage2KHR",
    "vkQueuePresentKHR", "vkCreateGraphicsPipelines", "vkCreateComputePipelines", "vkCreateShaderModule",
    "vkCreatePipelineCache", "vkGetPipelineCacheData", "vkMergePipelineCaches", "vkCreateSwapchainKHR",
    "vkCreateSharedSwapchainsKHR", "vkGetPastPresentationTimingGOOGLE", "vkGetRefreshCycleDurationGOOGLE",
    "vkDestroyDevice", "vkDestroyInstance", "vkDestroySwapchainKHR",
}
# The extensions whose commands Android's libvulkan.so exports by name, beside core's: the rest an app takes from
# vkGetInstanceProcAddr and vkGetDeviceProcAddr, and the guest's library keeps them to itself too.
EXPORTED_EXTENSIONS = {"VK_KHR_surface", "VK_KHR_swapchain", "VK_KHR_android_surface",
                       "VK_ANDROID_external_memory_android_hardware_buffer"}
# Commands of these first parameters go to a device's own table (vkGetDeviceProcAddr); the rest to the instance's.
DEVICE_HANDLES = {"VkDevice", "VkQueue", "VkCommandBuffer"}


def scope(reg):
    """The extensions, commands and types of the scope, in the registry's order, without the ones it does not have."""
    promoted = sorted(n for n, e in reg.extensions.items()
                      if e["promotedto"] in CORE[1:] and reg.supported(n))
    exts = list(dict.fromkeys([e for e in PROFILE + promoted + DEBUG if e in reg.extensions]))
    cmds, types = [], []
    for f in CORE:
        cmds += reg.features[f][0]
        types += reg.features[f][1]
    for e in exts:
        cmds += reg.extensions[e]["commands"]
        types += reg.extensions[e]["types"]
    return exts, list(dict.fromkeys(cmds)), types


def struct_closure(reg, names):
    """The structs named and every struct they hold, through members of any kind."""
    out, todo = set(), list(names)
    while todo:
        n = reg.real_struct_name(todo.pop())
        if n in out or n not in reg.structs:
            continue
        out.add(n)
        for m in reg.structs[n]["members"]:
            if reg.struct(m.type) is not None:
                todo.append(m.type)
    return out


class Gen:
    """What the generator knows of the scope, and the code of each part."""

    def __init__(self, reg, cmds, types, header_text):
        self.reg = reg
        self.cmds = cmds
        # The host's vulkan_core.h and vulkan_android.h: what they lack is newer than the runtime's build, and left out.
        self.header_text = header_text
        seeds = [t for t in types if reg.struct(t) is not None]
        for n in cmds:
            seeds += [p.type for p in reg.command(n)["params"] if reg.struct(p.type) is not None]
        self.structs = sorted(s for s in struct_closure(reg, seeds) if self.in_header(s))
        # The structs that need converters.
        self.nonplain = [s for s in self.structs if reg.needs_translation(s)]
        # Those that can be in a pNext chain, by their one sType.
        self.extending = [s for s in self.nonplain if reg.structs[s]["extends"]
                          and any(m.name == "sType" and m.values for m in reg.structs[s]["members"])]
        # The structs that can be answers: returned only, pointed at by a parameter that is not const, held by such a
        # struct, or in the pNext chain of one. Only these get prep_ and out_.
        self.outputs = {s for s in self.nonplain if reg.structs[s]["returnedonly"]}
        for n in cmds:
            self.outputs |= {reg.real_struct_name(p.type) for p in reg.command(n)["params"]
                             if p.ptr == 1 and not p.const and reg.struct(p.type) is not None}
        while True:
            more = set(self.outputs)
            for s in self.outputs & set(self.structs):
                more |= {reg.real_struct_name(m.type) for m in reg.structs[s]["members"] if m.ptr == 0 and reg.struct(m.type)}
            more |= {s for s in self.structs if set(reg.real_struct_name(e) for e in reg.structs[s]["extends"]) & self.outputs}
            if more == self.outputs:
                break
            self.outputs = more
        self.outputs &= set(self.nonplain)
        # The structs of the extensions the bridge does not offer, which it leaves out of pNext chains as it does
        # structs it does not know: no driver is to see them from an app that was not told of the extension.
        self.hidden = {reg.real_struct_name(t) for e in NOT_OFFERED if e in reg.extensions for t in reg.extensions[e]["types"]}
        self.unsupported = {}      # struct -> why it cannot be converted as an input (in_)
        self.unsupported_out = {}  # struct -> why it cannot be converted as an output (prep_ and out_)
        self.hooks = set()         # (hook, struct, member) of the hand-written member hooks
        self.fixups_used = set()   # the FIXUPS met, so that a name that is none is noticed
        self.when_used = set()     # the WHEN met, the same way

    def in_header(self, name):
        return re.search(r"\btypedef\s+(struct|union)\s+%s\b" % re.escape(name), self.header_text) is not None

    # ---- what a type is
    def plain(self, t):
        return not self.reg.needs_translation(t)

    def is_struct(self, t):
        return self.reg.struct(t) is not None

    def stype_of(self, s):
        for m in self.reg.structs[self.reg.real_struct_name(s)]["members"]:
            if m.name == "sType" and m.values:
                return m.values
        return None

    def guest_size(self, t):
        return self.reg.type_layout(t, "arm32")[0]

    def fix(self, t, at):
        """The call of a hand-written fixup after a value of type t was written to the guest at `at`; none for most."""
        t = self.reg.real_struct_name(t)
        if t not in FIXUPS:
            return []
        self.fixups_used.add(t)
        return [f"    fix_{t}(c, {at});"]

    def count_of(self, m, members, offsets):
        """The C expression of how many elements member m points at, from the member that its len names; None when
        the registry gives none the generator reads."""
        if not m.len or m.len.startswith("null-terminated") or m.len.startswith("latexmath"):
            return None
        first = m.len.split(",")[0]
        if first in members:
            cm, coff = members[first], offsets[first]
            if cm.type in ("uint64_t", "VkDeviceSize"):
                return f"static_cast<std::uint32_t>(rd64(p + {coff}))"
            return f"rd32(p + {coff})"
        if first.isdigit():
            return first
        return None

    # ---- one member of a struct, as guest -> host
    def member_in(self, s, m, off, offsets, members, out_mode=False):
        reg = self.reg
        h = f"h->{m.name}"
        at = f"p + {off}"
        t = m.type
        if m.name == "pNext" and m.ptr:
            # pNext is const void*, void* or a base struct's pointer, by the struct.
            fn = "chain_prep" if out_mode else "chain_in"
            return [f"    {h} = reinterpret_cast<decltype({h})>(const_cast<void*>({fn}(c, rd32({at}))));"]
        if m.name == "sType":
            return [f"    std::memcpy(&{h}, {at}, 4);"]
        if m.type in HOOKED_MEMBER_TYPES or (m.ptr and reg.basetypes.get(t, "x") is None):
            # A function of the app's, a window: the hand-written part knows what the host has for it.
            hook = f"hook_{s}_{m.name}"
            self.hooks.add((hook, s, m.name))
            return [f"    {h} = reinterpret_cast<decltype({h})>({hook}(c, rd32({at})));"]
        if m.ptr == 0:
            kind = reg.handle_kind(t)
            if kind == "dispatchable":
                if out_mode:
                    return []  # the host's answer, which out_ wraps
                if m.dims:
                    n = m.dims[0] if m.dims[0].isdigit() else str(reg.constants[m.dims[0]])
                    return [f"    for (int i = 0; i < {n}; ++i) {h}[i] = c.handle<{t}>(rd32({at} + 4 * i));"]
                return [f"    {h} = c.handle<decltype({h})>(rd32({at}));"]
            if t == "size_t":
                return [f"    {h} = rd32({at});"]
            if self.is_struct(t) and not self.plain(t):
                if m.dims:
                    self.unsupported[s] = f"{m.name}: an array of structs to translate held by value"
                    return [f"    // {m.name}: not converted"]
                fn = "prep" if out_mode else "in"
                return [f"    {fn}_{reg.real_struct_name(t)}(c, g + {off}, &{h});"]
            # An object named by its type and a 64-bit handle (debug names and tags): a dispatchable one by the host's
            # handle.
            if m.name == "objectHandle" and "objectType" in members and not out_mode:
                return [f"    std::memcpy(&{h}, {at}, sizeof {h});",
                        f"    {h} = c.object_in(rd32(p + {offsets['objectType']}), {h});"]
            # Scalars, enums, flags, non-dispatchable handles (uint64_t in the guest, a pointer here: the same 8 bytes),
            # fixed arrays of them and structs with nothing to translate, copied as they are.
            return [f"    std::memcpy(&{h}, {at}, sizeof {h});"]
        # Pointers.
        if out_mode:
            # In an output struct, a pointer the app set is an array the host fills: in place when its elements need
            # nothing.
            if t in ("void", "char") or (self.plain(t) and reg.handle_kind(t) != "dispatchable"):
                return [f"    {h} = static_cast<decltype({h})>(c.ptr(rd32({at})));"]
            self.unsupported_out[s] = f"{m.name}: an output array of elements to translate"
            return [f"    {h} = nullptr;  // not converted"]
        # A pointer the app may leave dangling where it is not used is read only where the guest has memory, and is
        # null to the host otherwise: some drivers read such pointers all the same.
        guard = "_checked" if m.noautovalidity else ""
        count = self.count_of(m, members, offsets)
        if m.ptr == 2 or (m.len and m.len.endswith(",null-terminated")):
            # Arrays of strings: layer and extension names.
            if t == "char" and count:
                return [f"    {h} = c.strings_in{guard}(rd32({at}), {count});"]
            self.unsupported[s] = f"{m.name}: pointer to pointers"
            return [f"    {h} = nullptr;  // not converted"]
        kind = reg.handle_kind(t)
        if kind == "dispatchable":
            if not count:
                self.unsupported[s] = f"{m.name}: dispatchable handles without a count"
                return [f"    {h} = nullptr;"]
            return [f"    {h} = c.handles_in{guard}<std::remove_cv_t<std::remove_pointer_t<decltype({h})>>>(rd32({at}), {count});"]
        if t in ("void", "char") or not self.is_struct(t) or self.plain(t):
            # Bytes, strings, scalars and arrays of them, structs with nothing to translate: the guest's memory as it is.
            # As many bytes as the elements take where the count is known, else the first.
            size = "1" if t in ("void", "char") else f"sizeof *{h}"
            n = f"std::uint64_t{{{count}}} * {size}" if count else size
            if guard:
                return [f"    {h} = static_cast<decltype({h})>(c.ptr_checked(rd32({at}), {n}));"]
            # Checked all the same in a struct that such a pointer led to (VkCtx::ptr_in), whose own pointers are garbage
            # where it is.
            return [f"    {h} = static_cast<decltype({h})>(c.ptr_in(rd32({at}), {n}));"]
        rt = reg.real_struct_name(t)
        if count is None:
            if m.len:
                self.unsupported[s] = f"{m.name}: length '{m.len}' the generator does not read"
                return [f"    {h} = nullptr;  // not converted"]
            count = "1"
        return [f"    {h} = c.array_in{guard}<{rt}>(rd32({at}), {count}, {self.guest_size(rt)}, &in_{rt});"]

    def member_out(self, s, m, off):
        """One member of a struct, as host -> guest, after the call."""
        reg = self.reg
        h = f"h->{m.name}"
        at = f"p + {off}"
        t = m.type
        if m.name == "pNext":
            return [f"    chain_out(c, {h}, rd32({at}));"]
        if m.name == "sType":
            return []
        if m.ptr:
            return []  # set by the app, filled in place (prep_)
        kind = reg.handle_kind(t)
        if kind == "dispatchable":
            if m.dims:
                n = m.dims[0] if m.dims[0].isdigit() else f"{reg.constants[m.dims[0]]}"
                return [f"    for (int i = 0; i < {n}; ++i) wr32({at} + 4 * i, c.wrap({h}[i], {self.kind_enum(t)}));"]
            return [f"    wr32({at}, c.wrap({h}, {self.kind_enum(t)}));"]
        if t == "size_t":
            return [f"    wr32({at}, static_cast<std::uint32_t>({h}));"]
        if self.is_struct(t) and not self.plain(t):
            return [f"    out_{reg.real_struct_name(t)}(c, g + {off}, &{h});"]
        lines = [f"    std::memcpy({at}, &{h}, sizeof {h});"]
        if self.is_struct(t) and not m.dims:
            lines += self.fix(t, f"g + {off}")
        return lines

    def kind_enum(self, t):
        return f"VkKind::k{t[2:]}"

    def struct_functions(self):
        """in_, prep_ and out_ of every struct that needs them."""
        reg = self.reg
        out = []
        for s in self.nonplain:
            st = reg.structs[s]
            if st["union"]:
                self.unsupported[s] = "a union to translate"
                continue
            size, _, offs = reg.struct_layout(s, "arm32")
            members = {m.name: m for m in st["members"]}
            offsets = {m.name: o for m, o in zip(st["members"], offs)}
            for mode in ("in", "prep", "out") if s in self.outputs else ("in",):
                const = "const " if mode == "out" else ""
                lines = [f"// {s}: {size} bytes in the guest",
                         f"void {mode}_{s}(VkCtx& c, std::uint32_t g, {const}{s}* h) {{",
                         "    std::uint8_t* p = c.at(g);", "    (void)p;"]
                # The members read only where they are used, once the others are there to say so.
                later = []
                for m, o in zip(st["members"], offs):
                    if m.bits:
                        self.unsupported[s] = "bit-fields"
                        continue
                    if mode == "in" and (s, m.name) in WHEN:
                        later.append((m, o))
                    elif mode == "out":
                        lines += self.member_out(s, m, o)
                    else:
                        lines += self.member_in(s, m, o, offsets, members, out_mode=(mode == "prep"))
                for m, o in later:
                    lines += self.member_when(s, m, o, offsets, members)
                if mode == "in" and s in POST_IN:
                    lines.append(f"    post_in_{s}(c, g, h);")
                if mode == "out":
                    lines += self.fix(s, "g")
                lines.append("}")
                out += lines
        return out

    def member_when(self, s, m, off, offsets, members):
        """A member of WHEN: converted as any other where used_<struct>_<member> says that it is used, null otherwise."""
        conv = self.member_in(s, m, off, offsets, members)
        start = f"    h->{m.name} = "
        # One assignment is all that a pointer to structs is given (member_in): its value becomes the condition's.
        if len(conv) != 1 or not conv[0].startswith(start) or not conv[0].endswith(";"):
            sys.exit(f"gen_vk: {s}.{m.name} is no member that WHEN can read only where it is used")
        self.when_used.add((s, m.name))
        return [f"{start}used_{s}_{m.name}(c, h) ? {conv[0][len(start):-1]} : nullptr;"]

    def chain_functions(self):
        """chain_in, chain_prep: the host struct for the guest's first struct of a chain that the bridge knows, whose own
        converter goes on with the rest (its pNext member); unknown ones are left out. chain_out: the same back."""
        out = []
        for mode in ("in", "prep"):
            out += [f"const void* chain_{mode}(VkCtx& c, std::uint32_t g) {{",
                    # Each struct the bridge knows reads the rest of the chain through its own pNext, with this function
                    # again: a chain that loops ends after 64 of them (VkChainLevel), or after 64 in a row that it skips.
                    "    const VkChainLevel level{c};",
                    "    if (level.too_deep()) return nullptr;",
                    "    for (int n = 0; g && n < 64; ++n) {",
                    # A struct is read only where the guest has its type and pNext, and converted only where it has all
                    # of it: the chain ends at one that is not there.
                    '        if (!c.in_memory(g, 8, "a struct of a pNext chain")) return nullptr;',
                    "        const std::uint8_t* p = c.at(g);",
                    "        const auto type = static_cast<VkStructureType>(rd32(p));",
                    "        switch (type) {"]
            for s in self.extending:
                if s in self.unsupported or s in self.hidden or (mode == "prep" and (s in self.unsupported_out or s not in self.outputs)):
                    continue
                out.append(f'        case {self.stype_of(s)}: {{ if (!c.in_memory(g, {self.guest_size(s)}, "a struct of a pNext chain")) return nullptr; '
                           f"auto* x = c.alloc<{s}>(1); {mode}_{s}(c, g, x); return x; }}")
            out += ["        default: c.unknown_in_chain(type); break;", "        }",
                    "        g = rd32(p + 4);", "    }", "    return nullptr;", "}"]
        out += ["void chain_out(VkCtx& c, const void* host, std::uint32_t g) {",
                "    if (!host) return;",
                "    const auto* b = static_cast<const VkBaseOutStructure*>(host);",
                "    // The host chain mirrors the guest's, less the structs it did not know: those are skipped in the guest's.",
                "    for (int n = 0; g && n < 64 && static_cast<VkStructureType>(rd32(c.at(g))) != b->sType; ++n) g = rd32(c.at(g) + 4);",
                "    if (!g || static_cast<VkStructureType>(rd32(c.at(g))) != b->sType) return;",
                "    switch (b->sType) {"]
        for s in self.extending:
            if s in self.unsupported_out or s not in self.outputs or s in self.hidden:
                continue
            out.append(f"    case {self.stype_of(s)}: out_{s}(c, g, reinterpret_cast<const {s}*>(b)); break;")
        out += ["    default: break;", "    }", "}"]
        return out

    # ---- commands
    def param_ctype(self, p):
        """The C type of a parameter, the text before its name: 'const VkInstanceCreateInfo*', 'VkDeviceSize'."""
        return p.text[: p.text.rfind(p.name)].strip()

    def thunk(self, name):
        """The host function of a command, or None when the generator cannot write it."""
        reg = self.reg
        c = reg.command(name)
        params, ret = c["params"], c["ret"]
        lines = [f"std::uint64_t vk_{name}(Thread& t) {{", "    VkCtx c{t};", "    Words w{t};"]
        args, post = [], []
        byname = {p.name: p for p in params}
        index = {p.name: i for i, p in enumerate(params)}
        for i, p in enumerate(params):
            a = f"a{i}"
            ct = self.param_ctype(p)
            kind = reg.handle_kind(p.type)
            if p.type == "VkAllocationCallbacks":
                # The host's own allocator, at create and destroy alike, as the specification allows.
                lines.append(f"    (void)w.u32();  // {p.name}: the host's own allocator")
                args.append("nullptr")
                continue
            if p.ptr == 0 and p.dims:
                # const float blendConstants[4]: a pointer in C.
                lines.append(f"    auto* {a} = static_cast<const {p.type}*>(c.ptr(w.u32()));")
                args.append(a)
                continue
            if p.ptr == 0:
                if kind == "dispatchable":
                    lines.append(f"    const VkObject* o{i} = c.object(w.u32());")
                    if i == 0:
                        # A command of no object of the bridge's: the app's handle is wrong.
                        lines.append(f'    if (!o{i}) return c.bad_handle("{name}");')
                        lines.append(f"    c.parent = o{i};")
                    lines.append(f"    auto {a} = o{i} ? static_cast<{p.type}>(o{i}->get()) : VK_NULL_HANDLE;")
                elif p.type == "size_t":
                    lines.append(f"    std::size_t {a} = w.u32();")
                elif p.type == "float":
                    # Floats come in core registers (softfp).
                    lines.append(f"    float {a} = as_float(w.u32());")
                elif reg.type_layout(p.type, "arm32")[0] == 8:
                    # 64-bit values (handles, sizes) in an aligned pair of words.
                    lines.append(f"    const std::uint64_t {a}_bits = w.u64();")
                    lines.append(f"    {ct} {a}; std::memcpy(&{a}, &{a}_bits, sizeof {a});")
                    # An object named by its type and a 64-bit handle (private data, a debug report): a dispatchable
                    # one by the host's handle.
                    if p.name in ("objectHandle", "object") and "objectType" in index:
                        lines.append(f"    {a} = c.object_in(static_cast<std::uint32_t>(a{index['objectType']}), {a});")
                else:
                    lines.append(f"    const std::uint32_t {a}_bits = w.u32();")
                    lines.append(f"    {ct} {a}; std::memcpy(&{a}, &{a}_bits, sizeof {a});")
                args.append(a)
                continue
            lines.append(f"    const std::uint32_t g{i} = w.u32();")
            # Its length, when another parameter gives it.
            count = None
            if p.len and p.len != "null-terminated":
                ln = p.len.split(",")[0]
                if "->" in ln:
                    owner, field = ln.split("->")
                    count = f"a{index[owner]}->{field}"
                elif ln in byname:
                    count = f"*a{index[ln]}" if byname[ln].ptr else f"a{index[ln]}"
            if kind == "dispatchable":
                if p.const:
                    lines.append(f"    auto {a} = c.handles_in<{p.type}>(g{i}, {count});")
                elif count:
                    # An array the host fills, wrapped into guest handles after.
                    lines.append(f"    {p.type}* {a} = g{i} ? c.alloc<{p.type}>({count}) : nullptr;")
                    post.append(f"    if (g{i} && result >= 0) for (std::uint32_t k = 0; k < static_cast<std::uint32_t>({count}); ++k) "
                                f"wr32(c.at(g{i}) + 4 * k, c.wrap({a}[k], {self.kind_enum(p.type)}));")
                else:
                    lines.append(f"    {p.type} {a}_one = VK_NULL_HANDLE;")
                    lines.append(f"    {p.type}* {a} = g{i} ? &{a}_one : nullptr;")
                    post.append(f"    if (g{i} && {a}_one) wr32(c.at(g{i}), c.wrap({a}_one, {self.kind_enum(p.type)}));")
                args.append(a)
                continue
            if p.type == "size_t":
                # A size the app gives and the host answers in (vkGetPipelineCacheData).
                lines.append(f"    std::size_t {a}_value = g{i} ? rd32(c.at(g{i})) : 0;")
                lines.append(f"    std::size_t* {a} = g{i} ? &{a}_value : nullptr;")
                post.append(f"    if (g{i}) wr32(c.at(g{i}), static_cast<std::uint32_t>({a}_value));")
                args.append(a)
                continue
            if p.ptr >= 2 or reg.basetypes.get(p.type, "x") is None:
                return None
            if self.is_struct(p.type) and not self.plain(p.type):
                rt = reg.real_struct_name(p.type)
                if rt in (self.unsupported if p.const else self.unsupported_out):
                    return None
                n = count or "1"
                if p.const:
                    lines.append(f"    auto* {a} = c.array_in<{rt}>(g{i}, {n}, {self.guest_size(rt)}, &in_{rt});")
                else:
                    # Output: the app's sType and pNext chain first, then the host's answer written back.
                    lines.append(f"    {rt}* {a} = g{i} ? c.alloc<{rt}>({n}) : nullptr;")
                    lines.append(f"    const std::uint32_t n{i} = g{i} ? static_cast<std::uint32_t>({n}) : 0;")
                    lines.append(f"    for (std::uint32_t k = 0; k < n{i}; ++k) prep_{rt}(c, g{i} + k * {self.guest_size(rt)}, &{a}[k]);")
                    # As many as the host says it wrote, when a count parameter says so.
                    after = f"*a{index[p.len]}" if (p.len and p.len in byname and byname[p.len].ptr) else f"n{i}"
                    post.append(f"    for (std::uint32_t k = 0; k < std::min<std::uint32_t>(n{i}, static_cast<std::uint32_t>({after})); ++k) "
                                f"out_{rt}(c, g{i} + k * {self.guest_size(rt)}, &{a}[k]);")
                args.append(a)
                continue
            lines.append(f"    auto* {a} = static_cast<{ct}>(c.ptr(g{i}));")
            # An answer of a struct the hand-written part changes, in the guest's memory where the host wrote it.
            if not p.const and self.is_struct(p.type) and reg.real_struct_name(p.type) in FIXUPS:
                n = f"*a{index[p.len]}" if (p.len and p.len in byname and byname[p.len].ptr) else (count or "1")
                fix = self.fix(p.type, f"g{i} + k * {self.guest_size(p.type)}")[0].strip()
                post.append(f"    if (g{i}) for (std::uint32_t k = 0; k < static_cast<std::uint32_t>({n}); ++k) {fix}")
            args.append(a)
        call = f"c.table()->{name}({', '.join(args)})"
        lines.append(f'    if (!c.table()->{name}) return c.missing("{name}");')
        if ret == "void":
            lines += [f"    {call};", "    const int result = 0;"]
        elif ret == "VkResult":
            lines.append(f"    const VkResult result = {call};")
        else:
            lines += [f"    const auto value = {call};", "    const int result = 0;"]
        lines += post
        if name == "vkFreeCommandBuffers":
            # The guest handles of the command buffers go with them.
            lines.append("    for (std::uint32_t k = 0; g3 && k < a2; ++k) c.forget(c.object(rd32(c.at(g3) + 4 * k)));")
        if name in AFTER:
            lines.append(f"    {AFTER[name]}(c, result);")
        lines.append("    (void)result;")
        if ret == "VkResult":
            lines.append("    return static_cast<std::uint32_t>(result);")
        elif ret == "void":
            lines.append("    return 0;")
        elif ret in ("uint64_t", "VkDeviceAddress", "VkDeviceSize"):
            lines.append("    return static_cast<std::uint64_t>(value);")
        else:
            lines.append("    return static_cast<std::uint32_t>(value);")
        lines.append("}")
        return lines


def guest_stub_macro():
    """The guest's stub of a command: the trap of guest/traps.S, then a look at the library's word for waiting debug
    messages, which the host sets when a message came for an app's callback during a call that could not run guest code.
    Then arm32_vk_deliver hands them over before the command returns, with its result kept."""
    return [
        "    .syntax unified",
        "    .arm",
        "    .text",
        "",
        ".macro vktrap name, number, visibility",
        "    .global \\name",
        # Not exported where Android's libvulkan.so does not export it either: found through the proc address queries.
        "    .ifc \\visibility,hidden",
        "    .hidden \\name",
        "    .endif",
        "    .type \\name, %function",
        "    .balign 4",
        "\\name:",
        "    push {r7, lr}",
        "    movw r7, #(\\number & 0xffff)",
        "    movt r7, #(\\number >> 16)",
        "    svc #0",
        # The word's address from its distance to here: the library is position independent.
        "    ldr ip, 2f",
        "1:  add ip, pc, ip",
        "    ldr ip, [ip]",
        "    cmp ip, #0",
        "    bne arm32_vk_deliver",
        "    pop {r7, pc}",
        "2:  .word arm32_vk_pending - (1b + 8)",
        "    .size \\name, . - \\name",
        ".endm",
        "",
        # The command's result in r0 and r1 stays as it was across the delivery.
        "    .hidden arm32_vk_deliver",
        "    .type arm32_vk_deliver, %function",
        "    .balign 4",
        "arm32_vk_deliver:",
        "    push {r0, r1}",
        f"    movw r7, #{DELIVER & 0xFFFF:#x}",
        f"    movt r7, #{DELIVER >> 16:#x}",
        "    svc #0",
        "    pop {r0, r1}",
        "    pop {r7, pc}",
        "    .size arm32_vk_deliver, . - arm32_vk_deliver",
        "",
    ]


def layout_check(reg, structs, abi):
    """C source that checks, with the compiler of that ABI, every member's offset and every struct's size and alignment
    as Registry.struct_layout works them out."""
    out = ["// Generated by runtime/tools/gen_vk.py. Do not edit.",
           "#define VK_USE_PLATFORM_ANDROID_KHR 1", "#include <stddef.h>", "#include <vulkan/vulkan.h>"]
    checks = 0
    for s in structs:
        size, align, offs = reg.struct_layout(s, abi)
        out.append(f'_Static_assert(sizeof({s}) == {size}, "{s} size");')
        out.append(f'_Static_assert(_Alignof({s}) == {align}, "{s} alignment");')
        checks += 2
        for m, o in zip(reg.structs[s]["members"], offs):
            # offsetof takes no bit-field.
            if m.bits:
                continue
            out.append(f'_Static_assert(offsetof({s}, {m.name}) == {o}, "{s}.{m.name}");')
            checks += 1
    out.append(f"/* {len(structs)} structs, {checks} checks */")
    return out, checks


def generate(xml, include, out):
    """Writes every output; returns the lines of the report."""
    reg = Registry(xml)
    exts, cmds, types = scope(reg)
    vk = os.path.join(include, "vulkan")
    header_text = open(os.path.join(vk, "vulkan_core.h")).read() + open(os.path.join(vk, "vulkan_android.h")).read()
    # The host's header decides: what it lacks (newer than it) is left out.
    cmds = [n for n in cmds if re.search(r"\bPFN_%s\b" % n, header_text)]
    exts = [e for e in exts if re.search(r"\b%s_SPEC_VERSION\b" % e.upper(), header_text)]
    g = Gen(reg, cmds, types, header_text)
    os.makedirs(out, exist_ok=True)
    funcs = g.struct_functions()
    chains = g.chain_functions()
    # The extensions of the exported commands.
    exported = {c for f in CORE for c in reg.features[f][0]}
    for e in EXPORTED_EXTENSIONS & set(reg.extensions):
        exported |= set(reg.extensions[e]["commands"])
    stubs, thunks, regs, names = [], [], [], []
    generated, hand, skipped, unoffered = [], [], [], []
    # The commands of the extensions not offered answer that they are not there, whatever they take.
    hidden_cmds = {c for e in NOT_OFFERED if e in reg.extensions for c in reg.extensions[e]["commands"]}
    waiting = 0
    for i, name in enumerate(cmds):
        names.append(name)
        if name in GUEST:
            hand.append(name)
            continue
        if name in WAITS:
            number = REENTRANT_BASE + waiting
            waiting += 1
        else:
            number = SIMPLE_BASE + i
        visibility = "global" if name in exported else "hidden"
        stubs.append(f"    vktrap {name}, {number:#x}, {visibility}")
        if name in HAND:
            regs.append(f"    register_host_fn({number:#x}, &vk_hand_{name});")
            hand.append(name)
            continue
        body = None if name in hidden_cmds else g.thunk(name)
        if body is None:
            # Nothing behind it, or nothing the generator can write: the guest learns that it is not there.
            thunks.append(f'std::uint64_t vk_{name}(Thread& t) {{ (void)t; return vk_not_bridged("{name}"); }}')
            (unoffered if name in hidden_cmds else skipped).append(name)
        else:
            thunks += body
            generated.append(name)
        regs.append(f"    register_host_fn({number:#x}, &vk_{name});")
    if len(cmds) > 0xFF0 or waiting > 0xFF0:
        sys.exit("gen_vk: more commands than the numbers have room for")
    missing = (HAND | GUEST | set(AFTER) | WAITS) - set(cmds)
    if missing - WAITS:
        sys.exit(f"gen_vk: no such commands in the scope: {sorted(missing - WAITS)}")
    unknown_fixups = (FIXUPS | POST_IN) - set(g.structs)
    if unknown_fixups:
        sys.exit(f"gen_vk: no such structs in the scope: {sorted(unknown_fixups)}")
    if WHEN - g.when_used:
        sys.exit(f"gen_vk: no such members in the scope: {sorted(WHEN - g.when_used)}")
    # The guest side.
    stubs.append(f"    vktrap arm32_vk_present, {PRESENT:#x}, hidden")
    stubs.append(f"    vktrap arm32_vk_loaded, {LOADED:#x}, hidden")
    regs.append(f"    register_host_fn({PRESENT:#x}, &vk_present);")
    regs.append(f"    register_host_fn({LOADED:#x}, &vk_loaded);")
    regs.append(f"    register_host_fn({DELIVER:#x}, &vk_deliver);")
    head = ["// Generated by runtime/tools/gen_vk.py from the Vulkan registry. Do not edit."]
    with open(os.path.join(out, "vk_stubs.S"), "w") as f:
        f.write("\n".join(head + guest_stub_macro() + stubs + ['    .section .note.GNU-stack, "", %progbits']) + "\n")
    # Sorted as strcmp sorts them, for the guest's binary search.
    ordered = sorted(names, key=lambda n: n.encode())
    procs = head + ["// The commands by name, as strcmp orders them: each one's stub, or the guest's own function."]
    procs += [f"void {n}(void);" for n in ordered if n not in GUEST]
    procs.append("static const struct vk_entry vk_entries[] = {")
    procs += [f'    {{"{n}", (void*)&{n}}},' for n in ordered]
    procs.append("};")
    procs.append(f"#define VK_ENTRY_COUNT {len(ordered)}u")
    with open(os.path.join(out, "vk_names.h"), "w") as f:
        f.write("\n".join(procs) + "\n")
    # The host side: the table, the converters, the hooks.
    hdr = head + ["#pragma once", '#include "vk_bridge.h"', "namespace arm32 {",
                  "// Every command of the scope, as the host's driver has it for an instance or a device.",
                  "struct VkTable {"]
    hdr += [f"    PFN_{n} {n} = nullptr;" for n in cmds]
    hdr.append("};")
    hdr.append("// Fills a table: an instance's (d null) through vkGetInstanceProcAddr, a device's commands through vkGetDeviceProcAddr.")
    hdr.append("void vk_load_table(VkTable& t, PFN_vkGetInstanceProcAddr gipa, VkInstance i, PFN_vkGetDeviceProcAddr gdpa, VkDevice d);")
    for s in g.nonplain:
        if reg.structs[s]["union"]:
            continue
        hdr.append(f"void in_{s}(VkCtx& c, std::uint32_t g, {s}* h);")
        if s in g.outputs:
            hdr.append(f"void prep_{s}(VkCtx& c, std::uint32_t g, {s}* h);")
            hdr.append(f"void out_{s}(VkCtx& c, std::uint32_t g, const {s}* h);")
    hdr.append("const void* chain_in(VkCtx& c, std::uint32_t g);")
    hdr.append("const void* chain_prep(VkCtx& c, std::uint32_t g);")
    hdr.append("void chain_out(VkCtx& c, const void* host, std::uint32_t g);")
    hdr.append("// Written by hand (src/vk_bridge.cpp).")
    for hook, s, m in sorted(g.hooks):
        hdr.append(f"void* {hook}(VkCtx& c, std::uint32_t g);  // {s}.{m}")
    for s in sorted(g.fixups_used):
        hdr.append(f"void fix_{s}(VkCtx& c, std::uint32_t g);")
    for s in sorted(POST_IN):
        hdr.append(f"void post_in_{s}(VkCtx& c, std::uint32_t g, {s}* h);")
    for s, m in sorted(g.when_used):
        hdr.append(f"bool used_{s}_{m}(VkCtx& c, const {s}* h);")
    for n in sorted(set(AFTER.values())):
        hdr.append(f"void {n}(VkCtx& c, VkResult result);")
    for n in hand:
        if n not in GUEST:
            hdr.append(f"std::uint64_t vk_hand_{n}(Thread& t);")
    hdr += ["std::uint64_t vk_present(Thread& t);", "std::uint64_t vk_loaded(Thread& t);", "std::uint64_t vk_deliver(Thread& t);"]
    hdr.append("// Registers the host function of every number (generated).")
    hdr.append("void vk_register_all();")
    hdr.append("// The guest's size of each struct the bridge converts.")
    for s in g.nonplain:
        hdr.append(f"constexpr std::uint32_t kGuestSize_{s} = {reg.struct_layout(s, 'arm32')[0]};")
    hdr.append("// Where the hand-written part finds members in the guest's structs.")
    for s in sorted(OFFSETS):
        _, _, offs = reg.struct_layout(s, "arm32")
        for m, o in zip(reg.structs[s]["members"], offs):
            hdr.append(f"constexpr std::uint32_t kGuestOffset_{s}_{m.name} = {o};")
    hdr.append("// An extension of the scope: its name, whether a device has it (else an instance), the revision the registry")
    hdr.append("// describes, and whether the app is told of it.")
    hdr.append("struct VkExtension {")
    hdr += ["    const char* name;", "    bool device;", "    std::uint32_t version;", "    bool offered;", "};"]
    hdr.append(f"extern const VkExtension kVkExtensions[{len(exts)}];")
    hdr.append("// The commands of the extensions that are not offered: not there for the app.")
    hdr.append("extern const char* const kVkHidden[];")
    hdr.append("extern const std::size_t kVkHiddenCount;")
    hdr.append("}  // namespace arm32")
    with open(os.path.join(out, "vk_convert.h"), "w") as f:
        f.write("\n".join(hdr) + "\n")
    # The table loader: device commands through vkGetDeviceProcAddr, the others through vkGetInstanceProcAddr.
    loader = ["void vk_load_table(VkTable& t, PFN_vkGetInstanceProcAddr gipa, VkInstance i, PFN_vkGetDeviceProcAddr gdpa, VkDevice d) {"]
    for n in cmds:
        first = reg.command(n)["params"][0].type
        # vkGetDeviceProcAddr is found through the instance, which has no device table yet.
        if first in DEVICE_HANDLES and n != "vkGetDeviceProcAddr":
            loader.append(f'    if (d && gdpa) t.{n} = reinterpret_cast<PFN_{n}>(gdpa(d, "{n}"));')
        else:
            loader.append(f'    if (!d) t.{n} = reinterpret_cast<PFN_{n}>(gipa(i, "{n}"));')
    loader.append("}")
    hidden = sorted(c for e in NOT_OFFERED if e in reg.extensions for c in reg.extensions[e]["commands"] if c in cmds)
    body = head + ['#include "vk_convert.h"', "#include <algorithm>", "#include <cstring>", "#include <type_traits>",
                   "namespace arm32 {"]
    body.append(f"const VkExtension kVkExtensions[{len(exts)}] = {{")
    for e in exts:
        x = reg.extensions[e]
        offered = "false" if e in NOT_OFFERED else "true"
        body.append(f'    {{"{e}", {"true" if x["type"] == "device" else "false"}, {x["version"]}, {offered}}},')
    body.append("};")
    body.append("const char* const kVkHidden[] = {" + ", ".join(f'"{c}"' for c in hidden) + "};")
    body.append(f"const std::size_t kVkHiddenCount = {len(hidden)};")
    body += loader + funcs + chains + thunks
    body.append("void vk_register_all() {")
    body += regs
    body.append("}")
    body.append("}  // namespace arm32")
    with open(os.path.join(out, "vk_thunks.cpp"), "w") as f:
        f.write("\n".join(body) + "\n")
    checks = 0
    for abi in ("arm32", "arm64"):
        text, checks = layout_check(reg, g.structs, abi)
        with open(os.path.join(out, f"vk_layout_{abi}.c"), "w") as f:
            f.write("\n".join(text) + "\n")
    rep = [f"scope: {len(cmds)} commands the host's header has, {len(exts)} extensions ({len(set(exts) - set(NOT_OFFERED))} offered)",
           f"structs: {len(g.structs)}, {len(g.nonplain)} of them converted, {len(g.extending)} in pNext chains, {checks} layout checks for each ABI",
           f"commands: {len(generated)} generated, {len(hand)} written by hand, {len(unoffered)} of extensions not offered, "
           f"{len(skipped)} the generator could not write",
           f"reentrant: {waiting}",
           f"structs that can be answers: {len(g.outputs)}",
           f"structs not converted whole: {len(g.unsupported)} as inputs, {len(g.unsupported_out)} as outputs"]
    rep += [f"  in  {s}: {why}" for s, why in sorted(g.unsupported.items())]
    rep += [f"  out {s}: {why}" for s, why in sorted(g.unsupported_out.items())]
    rep.append(f"member hooks: {len(g.hooks)}: " + " ".join(sorted(f"{s}.{m}" for _, s, m in g.hooks)))
    rep.append("written by hand: " + " ".join(hand))
    rep.append("not offered: " + " ".join(f"{e} ({why})" for e, why in NOT_OFFERED.items() if e in exts))
    rep.append("the generator could not write: " + " ".join(skipped))
    with open(os.path.join(out, "vk_report.txt"), "w") as f:
        f.write("\n".join(rep) + "\n")
    return rep


def main():
    if len(sys.argv) != 4:
        sys.exit("usage: gen_vk.py <vk.xml> <folder with vulkan/vulkan_core.h> <output folder>")
    rep = generate(*sys.argv[1:4])
    # The first lines; the rest is in vk_report.txt.
    print("gen_vk: " + "; ".join(rep[:4]))


if __name__ == "__main__":
    main()
