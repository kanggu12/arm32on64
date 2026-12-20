# Test data

`package-key.pem` is an RSA key of 3072 bits made for the tests alone (`openssl genpkey -algorithm RSA -pkeyopt
rsa_keygen_bits:3072`). The certificates `ForPackage` makes from it are compared with their bytes as they were made for
0.4.1, so that a change to them is seen before it makes the updates of packed apps fail.
