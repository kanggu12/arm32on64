package arm32on64;

/**
 * The steps an import shows, in their order: the command's own while it packs (Reading, Adding the runtime, Signing, and
 * Writing for a bundle, which the signing row takes), then the app's: Installing or Saving, and Copying expansion files.
 */
final class Steps {
    private Steps() {
    }

    /** Each step as the name it goes by and the key of its words, for a job's mode, with expansion files or without. */
    static String[][] of(int mode, boolean obbs) {
        String[][] pack = {{"Reading", "step_reading"}, {"Adding the runtime", "step_runtime"}, {"Signing", "step_signing"}};
        String[][] out;
        if (mode == Job.TO_FILE) {
            out = new String[][] {pack[0], pack[1], pack[2], {"Saving", "step_saving"}};
        } else if (mode == Job.AS_IS) {
            out = new String[][] {{"Installing", "step_installing"}};
        } else {
            out = new String[][] {pack[0], pack[1], pack[2], {"Installing", "step_installing"}};
        }
        if (obbs && mode != Job.TO_FILE) {
            String[][] more = new String[out.length + 1][];
            System.arraycopy(out, 0, more, 0, out.length);
            more[out.length] = new String[] {"Copying expansion files", "step_obbs"};
            out = more;
        }
        return out;
    }

    /** Whether the job's step is the row's: Writing finishes the signed APKs, which the signing row shows. */
    static boolean same(String row, String step) {
        return row.equals(step) || row.equals("Signing") && step.equals("Writing");
    }
}
