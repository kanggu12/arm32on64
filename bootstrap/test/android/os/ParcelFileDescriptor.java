package android.os;

import java.io.IOException;
import java.io.PipedInputStream;
import java.io.PipedOutputStream;

/** Android's class of this name, as far as AppData uses it: a pipe within this process, as small as a phone's. */
public class ParcelFileDescriptor {
    private PipedInputStream in;
    private PipedOutputStream out;

    public static ParcelFileDescriptor[] createReliablePipe() throws IOException {
        ParcelFileDescriptor from = new ParcelFileDescriptor(), to = new ParcelFileDescriptor();
        from.in = new PipedInputStream(1 << 16);
        to.out = new PipedOutputStream(from.in);
        return new ParcelFileDescriptor[] {from, to};
    }

    /** The end to read from. */
    public static class AutoCloseInputStream extends java.io.FilterInputStream {
        public AutoCloseInputStream(ParcelFileDescriptor from) {
            super(from.in);
        }
    }

    /** The end to write to. */
    public static class AutoCloseOutputStream extends java.io.FilterOutputStream {
        public AutoCloseOutputStream(ParcelFileDescriptor to) {
            super(to.out);
        }

        @Override
        public void write(byte[] b, int off, int n) throws IOException {
            out.write(b, off, n);
        }
    }
}
