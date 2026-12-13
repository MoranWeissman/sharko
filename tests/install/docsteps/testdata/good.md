# A fixture page

<!-- verify: fx-install -->
```bash
helm install demo oci://example.test/chart --namespace demo
```

<!-- verify: fx-same -->
```bash
helm install demo oci://example.test/chart --namespace demo
```

<!-- verify: fx-pipe -->
```bash
kubectl get secret demo -o jsonpath='{.data.password}' | base64 -d
```

<!-- verify: fx-two -->
```bash
# first example
sharko add-cluster a --creds-source eks-token
# second example
sharko add-cluster a --creds-source secret-kubeconfig --secret-path x
```
